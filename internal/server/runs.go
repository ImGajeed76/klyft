package server

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

// RunStep is one request within a run.
type RunStep struct {
	Request string
	Outcome string
	Message string
	Polls   int
	Elapsed time.Duration

	Title   string
	Details []run.Detail
}

// Done reports whether the run has finished.
func (r *Run) Done() bool { return !r.Finished.IsZero() }

// RunStore keeps runs in memory only.
//
// Running and not-yet-collected runs live here; finished ones are dropped once
// collected or after a TTL. Nothing is written to disk, so klyft keeps its
// promise of having no database, and the browser holds the durable history.
type RunStore struct {
	mu   sync.Mutex
	runs map[string]*Run
}

// The two things a run can be. A request describes itself through its own meta
// block; a klyft is a container for several and describes nothing.
const (
	KindRequest = "request"
	KindKlyft   = "klyft"
)

func (s *RunStore) start(r *Run) *Run {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.sweepLocked()

	r.Started = time.Now()
	r.Outcome = web.OutcomeRunning
	s.runs[r.ID] = r
	return r
}

// StepStarted marks the first pending step for request as running.
func (s *RunStore) StepStarted(id, request string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	if !ok {
		return
	}
	for i := range r.Steps {
		if r.Steps[i].Request == request && r.Steps[i].Outcome == web.OutcomePending {
			r.Steps[i].Outcome = web.OutcomeRunning
			return
		}
	}
}

// DescribeStep records what the running step is, while it is still running.
//
// Matched by request id against the step already marked running, so a plan that
// names the same request twice describes the one actually in flight.
func (s *RunStore) DescribeStep(id, request, title string, details []run.Detail) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	if !ok {
		return
	}
	for i := range r.Steps {
		if r.Steps[i].Request == request && r.Steps[i].Outcome == web.OutcomeRunning {
			r.Steps[i].Title = title
			r.Steps[i].Details = details
			return
		}
	}
}

// StepFinished records how a step ended.
//
// Fills the matching planned entry so rows never reorder under a reader
// watching them; a step with no entry in the plan is appended.
func (s *RunStore) StepFinished(id string, step RunStep) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	if !ok {
		return
	}
	for i := range r.Steps {
		if r.Steps[i].Request == step.Request &&
			(r.Steps[i].Outcome == web.OutcomePending || r.Steps[i].Outcome == web.OutcomeRunning) {
			r.Steps[i] = step
			return
		}
	}
	r.Steps = append(r.Steps, step)
}

func (s *RunStore) finishLocked(id string, res *run.Result) *Run {
	r, ok := s.runs[id]
	if !ok {
		return nil
	}
	r.Finished = time.Now()
	r.Outcome = string(res.Outcome)
	r.Message = res.Message
	r.Status = res.Status
	r.Polls = res.Polls
	return r
}

// sweepLocked drops finished runs after their TTL.
//
// Deliberately not dropped on first collection. Two things watch a submit, the
// running screen and the run panel, and forgetting it as soon as one of them
// reads it would make the other show a run that had vanished. The TTL bounds
// the map on its own. Running entries are never swept: their own timeout bounds
// them.
func (s *RunStore) sweepLocked() {
	cutoff := time.Now().Add(-runTTL)
	for id, r := range s.runs {
		if r.Done() && r.Finished.Before(cutoff) {
			delete(s.runs, id)
		}
	}
}

// handleAction fires one request and returns its run id immediately.
//
// The id is returned before execution finishes so the browser can store it and
// still find the run after a reload. A tab closed mid-flight loses nothing the
// browser had not already recorded.
func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("request")

	target, ok := s.conf().Request[name]
	if !ok {
		http.Error(w, "no such request", http.StatusNotFound)
		return
	}
	if !s.hasCredentials(r) {
		http.Error(w, "not unlocked", http.StatusUnauthorized)
		return
	}
	if s.opts.Debug && !s.opts.AllowWrite && !target.IsSafe() {
		http.Error(w,
			"debug mode refuses write requests; restart with --allow-write to permit them",
			http.StatusForbidden)
		return
	}

	id, err := newRunID()
	if err != nil {
		http.Error(w, "could not start a run", http.StatusInternalServerError)
		return
	}

	scope := scopeFromQuery(r.URL.Query())
	creds := s.credentials(r)
	s.runs.Start(id, name)

	// Detached from the request context on purpose: the run outlives the HTTP
	// call that started it, and cancelling because the browser moved on would
	// abandon an operation already under way upstream.
	go func() {
		// No deadline of its own: send.timeout and poll.timeout already bound
		// this, and a second ceiling overrode a config asking to wait longer.
		ctx := context.Background()

		exec := s.executorFor(creds)
		exec.Describe = func(title string, details []run.Detail) {
			s.runs.Describe(id, title, details)
		}
		res := exec.DoSupplied(ctx, target, scope)
		s.runs.Finish(id, res)

		s.log.Info("run finished",
			"run", id, "request", name,
			"outcome", string(res.Outcome), "status", res.Status)
	}()

	writeRunStarted(w, id, name)
}

// Field names in the run JSON, shared by the response body and the htmx event
// so the browser reads one shape however a run was started.
const (
	fieldID      = "id"
	fieldRequest = "request"
	fieldKind    = "kind"
	fieldBadge   = "badge"
	fieldTitle   = "title"
	fieldDetails = "details"
)

// writeRunStarted answers a started run.
//
// The id goes back before the work finishes, so the browser can record it and
// still find the run after a reload. The HX-Trigger header is what tells the
// page to start following it without any page-specific script.
func writeRunStarted(w http.ResponseWriter, id, name string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("HX-Trigger", runStartedTrigger(id, name, KindRequest))
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, map[string]any{fieldID: id, fieldRequest: name})
}

// runStartedTrigger tells the panel what has begun, kind included: the row is
// drawn from this before any poll answers, and a klyft that arrives looking
// like a request draws the wrong icon and offers the wrong click.
func runStartedTrigger(id, name, kind string) string {
	return `{"klyft:run-started":{"` + fieldID + `":"` + id +
		`","` + fieldRequest + `":"` + name +
		`","` + fieldKind + `":"` + kind + `"}}`
}

// handleRun reports on a run by its id.
func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	run, ok := s.runs.Get(id)
	if !ok {
		http.NotFound(w, r)
		return
	}

	// The badge class travels with the outcome. The run panel is the one place
	// the browser builds DOM itself, and a second copy of this mapping in
	// JavaScript is a copy that drifts: it already lacked "pending" and agreed
	// with the server only by falling through to a default that happened to
	// match.
	body := map[string]any{
		fieldID:      run.ID,
		fieldRequest: run.Request,
		fieldKind:    run.Kind,
		fieldTitle:   run.Title,
		fieldDetails: run.Details,
		"outcome":    run.Outcome,
		fieldBadge:   web.BadgeClassForOutcome(run.Outcome),
		"done":       run.Done(),
		"started":    run.Started.UTC().Format(time.RFC3339),
	}
	if run.Message != "" {
		body["message"] = run.Message
	}
	if run.Status != 0 {
		body["status"] = run.Status
	}
	if run.Polls > 0 {
		body["polls"] = run.Polls
	}
	if len(run.Steps) > 0 {
		steps := make([]map[string]any, 0, len(run.Steps))
		for _, st := range run.Steps {
			step := map[string]any{
				fieldRequest: st.Request,
				fieldTitle:   st.Title,
				fieldDetails: st.Details,
				"outcome":    st.Outcome,
				fieldBadge:   web.BadgeClassForOutcome(st.Outcome),
			}
			if st.Message != "" {
				step["message"] = st.Message
			}
			if st.Elapsed > 0 {
				step["elapsed"] = st.Elapsed.Round(time.Millisecond).String()
			}
			steps = append(steps, step)
		}
		body["steps"] = steps
	}
	if run.Done() {
		body["elapsed"] = run.Finished.Sub(run.Started).Round(time.Millisecond).String()
	}

	w.Header().Set("Content-Type", "application/json")
	writeJSON(w, body)
}

// scopeFromQuery turns a button's wired inputs into a scope.
//
// Values arrive already rendered by the page that drew the button, so a row's
// vmid reaches the request without the server having to re-derive which row was
// clicked.
func scopeFromQuery(q url.Values) eval.Scope {
	scope := make(eval.Scope, len(q))
	for k := range q {
		scope[k] = q.Get(k)
	}
	return scope
}

// withInputs appends a button's wiring to where it points.
//
// A POST carries it as the query string the action reads; a link to a klyft
// carries it as what the first step is prefilled from. Both are a URL, so both
// go the same way, and a button with nothing wired keeps a clean one.
func withInputs(target string, inputs map[string]config.Expr, scope eval.Scope, s *Server) string {
	q := encodeInputs(inputs, scope, s)
	if q == "" {
		return target
	}
	return target + "?" + q
}

// encodeInputs renders a call site's wiring into query parameters.
//
// A pair that rendered to nothing is left out rather than sent empty. Present
// beats a declared default at both ends, so a row missing the field would
// otherwise blank whatever the callee said to fall back to, and the config
// would say `default = "safe"` while the wire said "".
func encodeInputs(inputs map[string]config.Expr, scope eval.Scope, s *Server) string {
	q := make(url.Values, len(inputs))
	for name, expr := range inputs {
		if v := s.render(string(expr), scope); v != "" {
			q.Set(name, v)
		}
	}
	return q.Encode()
}
