package server

import (
	"context"
	"net/http"
	"net/url"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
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

// The keys klyft answers a started run with, and repeats in the htmx event that
// tells the panel to record it. Spelled once, because the browser reads the two
// as one shape: see recordRun in app.js.
const (
	fieldID      = "id"
	fieldRequest = "request"
	fieldKind    = "kind"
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
