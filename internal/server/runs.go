package server

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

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
	fieldResult  = "result"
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

		// Only a klyft has a result screen, and only one whose config declared
		// a meta block has anything to put on it. Sent rather than derived in
		// the browser, because the panel cannot see the config.
		if k, isKlyft := s.conf().Klyft[run.Request]; run.Kind == KindKlyft && isKlyft && k.HasResult() {
			body[fieldResult] = klyftResultHref(k, run.ID)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	writeJSON(w, body)
}

// scopeFromQuery turns a button's wired inputs into a scope.
//
// Values arrive already rendered by the page that drew the button, so a row's
// id reaches the request without the server having to re-derive which row was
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
