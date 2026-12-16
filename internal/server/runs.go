package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"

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

	g := s.live.current.Load()
	target, ok := g.cfg.Request[name]
	if !ok {
		http.Error(w, "no such request", http.StatusNotFound)
		return
	}
	creds, ok := g.checkCredentials(r)
	if !ok {
		http.Error(w, "not unlocked", http.StatusUnauthorized)
		return
	}

	s.startAction(w, s.executorFrom(g, creds), target, scopeFromQuery(r.URL.Query()))
}

func (s *Server) startAction(w http.ResponseWriter, exec *run.Executor, target *config.Request, scope eval.Scope) {
	name := target.ID
	id, err := newRunID()
	if err != nil {
		http.Error(w, "could not start a run", http.StatusInternalServerError)
		return
	}

	s.runs.Start(id, name)

	// Detached from the request context on purpose: the run outlives the HTTP
	// call that started it, and cancelling because the browser moved on would
	// abandon an operation already under way upstream.
	go func() {
		// No deadline of its own: send.timeout and poll.timeout already bound
		// this, and a second ceiling overrode a config asking to wait longer.
		ctx := context.Background()

		exec.Describe = func(title string, details []run.Detail) {
			s.runs.Describe(id, title, details)
		}
		res := exec.DoSupplied(ctx, target, scope)
		s.runs.Finish(id, res)

		s.logResult(ctx, "run finished", name, res, slog.String("run", id))
	}()

	writeRunStarted(w, id, name)
}

// writeRunStarted answers a started run.
//
// The id goes back before the work finishes, so the browser can record it and
// still find the run after a reload. The HX-Trigger header is what tells the
// page to start following it without any page-specific script.
func writeRunStarted(w http.ResponseWriter, id, name string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("HX-Trigger", runStartedTrigger(id, name, KindRequest))
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, map[string]any{web.RunFieldID: id, web.RunFieldRequest: name})
}

// runStartedTrigger tells the panel what has begun, kind included: the row is
// drawn from this before any poll answers, and a klyft that arrives looking
// like a request draws the wrong icon and offers the wrong click.
//
// Marshalled, because a request id is a file's basename and a filename may
// carry a quote. Concatenated, `we"ird.toml` produced a header htmx could not
// parse, so the event never fired and the run never appeared, with nothing
// logged and `verify` reporting no errors.
func runStartedTrigger(id, name, kind string) string {
	out, err := json.Marshal(map[string]any{
		web.RunStartedEvent: map[string]string{
			web.RunFieldID:      id,
			web.RunFieldRequest: name,
			web.RunFieldKind:    kind,
			// A redraw can detach the triggering button before the response arrives.
			"target": "body",
		},
	})
	if err != nil {
		// String fields only. Unreachable, and an empty header
		// is better than a malformed one: htmx ignores it and the run is never
		// shown. The id is in the body too, but the action asks for no swap, so
		// nothing reads it.
		return ""
	}
	return string(out)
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

// actionQuery builds the query shared by named actions and klyft links.
// An intentionally blank value lets the destination choose its default.
// A failed expression must withhold the entire destination instead.
func (s *Server) actionQuery(a *config.Action, disabled config.Expr, local buttonScope) (string, bool) {
	if s.actionUnavailable(*a, disabled, local) {
		return "", false
	}
	q := make(url.Values, len(a.Input))
	for name, expr := range a.Input {
		input := s.resolveValue(name, config.Value{Expr: expr}, bindings{values: local.values})
		if input.unavailable {
			return "", false
		}
		if v := eval.Stringify(input.value); v != "" {
			q.Set(name, v)
		}
	}
	if len(q) == 0 {
		return "", true
	}
	return "?" + q.Encode(), true
}

// A result's message belongs in the run panel. Logs carry only an HTTP
// status or a fixed failure category, even at debug level.
func (s *Server) logResult(ctx context.Context, message, request string, res *run.Result, attrs ...slog.Attr) {
	attrs = append(attrs, slog.String("request", request), slog.String("outcome", string(res.Outcome)))
	if res.Status != 0 {
		attrs = append(attrs, slog.Int("status", res.Status))
	} else if res.Cause != "" {
		attrs = append(attrs, slog.String("cause", res.Cause))
	}
	s.log.LogAttrs(ctx, outcomeLevel(res.Outcome), message, attrs...)
}

// Keep failed runs visible at the default log level. Routine completions
// and intentional skips are available when an operator wants an activity log.
func outcomeLevel(outcome run.Outcome) slog.Level {
	if outcome == run.OutcomeOK || outcome == run.OutcomeSkipped {
		return slog.LevelInfo
	}
	return slog.LevelError
}
