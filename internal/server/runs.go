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
)

// runTTL is how long a finished run stays fetchable after nobody collects it.
const runTTL = 15 * time.Minute

// Run is one execution, identified by an unguessable id.
//
// The id is the capability: whoever holds it may fetch the result. At 122 bits
// there is nothing to guess, so klyft needs no notion of who a visitor is and
// cannot leak one visitor's runs to another.
type Run struct {
	ID       string
	Request  string
	Started  time.Time
	Finished time.Time
	Outcome  string
	Message  string
	Status   int
	Polls    int

	// Steps is what the chain has done so far, appended as it goes.
	//
	// A submit is several requests, and "running" on its own tells someone
	// nothing about where it has got to. Recording each one is what lets the
	// screen say the clone finished and the start is still waiting.
	Steps []RunStep
}

// RunStep is one request within a run.
type RunStep struct {
	Request string
	Outcome string
	Message string
	Polls   int
	Elapsed time.Duration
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

// NewRunStore builds an empty store.
func NewRunStore() *RunStore {
	return &RunStore{runs: make(map[string]*Run)}
}

// Start records a run beginning and returns it.
func (s *RunStore) Start(id, request string) *Run {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.sweepLocked()

	r := &Run{ID: id, Request: request, Started: time.Now(), Outcome: "running"}
	s.runs[id] = r
	return r
}

// Finish records how a run ended.
func (s *RunStore) Finish(id string, res *run.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	if !ok {
		return
	}
	r.Finished = time.Now()
	r.Outcome = string(res.Outcome)
	r.Message = res.Message
	r.Status = res.Status
	r.Polls = res.Polls
}

// AddStep records one request within a run, as soon as it finishes, so a screen
// watching the run can show progress rather than only the final answer.
func (s *RunStore) AddStep(id string, step RunStep) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if r, ok := s.runs[id]; ok {
		r.Steps = append(r.Steps, step)
	}
}

// Get returns a run by id.
func (s *RunStore) Get(id string) (*Run, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.runs[id]
	return r, ok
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
		ctx, cancel := context.WithTimeout(context.Background(), run.DefaultPollTimeout)
		defer cancel()

		exec := run.NewExecutor(&s.conf().Global, s.exprCache(), creds, s.lookupRequest)
		res := exec.Do(ctx, target, nil, scope)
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
)

// writeRunStarted answers a started run.
//
// The id goes back before the work finishes, so the browser can record it and
// still find the run after a reload. The HX-Trigger header is what tells the
// page to start following it without any page-specific script.
func writeRunStarted(w http.ResponseWriter, id, name string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("HX-Trigger",
		`{"klyft:run-started":{"`+fieldID+`":"`+id+`","`+fieldRequest+`":"`+name+`"}}`)
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, map[string]any{fieldID: id, fieldRequest: name})
}

// handleRun reports on a run by its id.
func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	run, ok := s.runs.Get(id)
	if !ok {
		http.NotFound(w, r)
		return
	}

	body := map[string]any{
		fieldID:      run.ID,
		fieldRequest: run.Request,
		"outcome":    run.Outcome,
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
				"outcome":    st.Outcome,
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

// encodeInputs renders a call site's wiring into query parameters.
func encodeInputs(inputs map[string]config.Expr, scope eval.Scope, s *Server) string {
	q := make(url.Values, len(inputs))
	for name, expr := range inputs {
		q.Set(name, s.render(string(expr), scope))
	}
	return q.Encode()
}
