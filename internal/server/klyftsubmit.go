package server

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

// The write end of a klyft: the review of what was collected, the submit chain,
// and the run it produces.

// reviewItems lists what has been collected, labelled the way the forms did.
//
// Every step is drawn, because the review has to agree with what submit will
// use.
func (s *Server) reviewItems(
	ctx context.Context, k *config.Klyft, values formValues, creds map[string]string,
) ([]web.ReviewItem, klyftState) {
	var out []web.ReviewItem

	_, trail := s.walkBlocks(ctx, k, len(k.Step), creds,
		func(st klyftStep, index int, scope eval.Scope, ahead bool) {
			if ahead {
				return
			}
			elements, local := s.drawStep(ctx, st, index, values, scope, creds)

			for i := range elements {
				if e := &elements[i]; e.Collects && e.Name != "" {
					out = append(out, reviewItem(e))
				}
			}
			mergeScope(scope, s.formOutputs(st.form, local))
		})

	// The trail comes back so the stepper can leave out the steps the walk found
	// disabled, without walking a second time to find them.
	return out, klyftState{index: trail.landed, reached: trail.reached, skipped: trail.skipped}
}

func reviewItem(e *web.ElementView) web.ReviewItem {
	value := e.Value
	switch e.Kind {
	case string(config.ElementMultiselect):
		// The only kind whose every value is part of the answer.
		value = strings.Join(e.Values, ", ")
	case string(config.ElementToggle):
		// Off is an answer, so it renders as a value rather than as nothing.
		value = strconv.FormatBool(e.Checked)
	}

	return web.ReviewItem{
		Label:  elementLabel(e),
		Value:  value,
		Secret: e.Kind == string(config.ElementSecret),
	}
}

func elementLabel(e *web.ElementView) string {
	if e.Label != "" {
		return e.Label
	}
	return e.Name
}

// handleKlyftSubmit runs a klyft's submit chain.
//
// Steps and submit are separate for exactly this reason: this is the only place
// in a klyft where anything is written, so there is one path that changes
// something and one place that records the run.
func (s *Server) handleKlyftSubmit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	k, ok := s.conf().Klyft[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !s.hasCredentials(r) {
		http.Error(w, "not unlocked", http.StatusUnauthorized)
		return
	}
	if s.opts.Debug && !s.opts.AllowWrite {
		http.Error(w,
			"debug mode refuses write requests; restart with --allow-write to permit them",
			http.StatusForbidden)
		return
	}

	values, _, _ := s.formState(r)

	// Every step, not just the last one. Reaching submit means passing each gate
	// on the way, but nothing forces a caller to have walked the flow at all.
	if bad := s.firstIncompleteStep(r, k, values, len(k.Step)); bad.Step >= 0 {
		s.renderKlyft(w, r, k, values, bad.Step, false, bad)
		return
	}

	runID, err := newRunID()
	if err != nil {
		http.Error(w, "could not start a run", http.StatusInternalServerError)
		return
	}

	creds := s.credentials(r)
	plan := make([]string, 0, len(k.Submit))
	for i := range k.Submit {
		plan = append(plan, k.Submit[i].Use)
	}
	s.runs.StartKlyft(runID, k.ID, klyftTitle(k), plan)

	// Detached from the request context: the flow outlives the click that
	// started it, and abandoning it because the browser navigated away would
	// leave an operation half done upstream.
	go s.runSubmit(runID, k, values, creds)

	// The run panel follows every run, however it was started, so the trigger
	// goes out here as well as the screen. Without it a submit would be the one
	// kind of run with no history.
	w.Header().Set("HX-Trigger", runStartedTrigger(runID, k.ID, KindKlyft))

	// The response is the running screen, not a status code. A submit takes the
	// user somewhere: there is nothing more to fill in, Back and Run would both
	// be wrong, and what they need now is to watch it happen.
	s.renderRun(w, r, k, runID)
}

// handleKlyftRun renders a run in progress, polled by the page it replaced.
func (s *Server) handleKlyftRun(w http.ResponseWriter, r *http.Request) {
	k, ok := s.conf().Klyft[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.renderRun(w, r, k, r.PathValue("run"))
}

// renderRun draws a run's progress.
func (s *Server) renderRun(w http.ResponseWriter, r *http.Request, k *config.Klyft, runID string) {
	view := &web.KlyftView{
		ID:      k.ID,
		Title:   klyftTitle(k),
		RunID:   runID,
		Running: true,
	}

	rec, ok := s.klyftRun(k, runID)
	if !ok {
		// Collected already, or the server restarted. Say so rather than
		// showing an empty progress list forever.
		view.RunDone = true
		view.RunOutcome = "gone"
		view.RunMessage = "This run is no longer being tracked."
	} else {
		view.RunDone = rec.Done()
		view.RunOutcome = rec.Outcome
		view.RunMessage = rec.Message
		for _, st := range rec.Steps {
			view.RunSteps = append(view.RunSteps, web.RunStepView{
				Request: st.Request,
				Outcome: st.Outcome,
				Message: st.Message,
				Polls:   st.Polls,
				Elapsed: roundElapsed(st.Elapsed),
				Badge:   web.BadgeClassForOutcome(st.Outcome),
				Title:   st.Title,
				Details: st.Details,
			})
		}
	}

	// Only once the work is over, and only when the klyft has something to
	// say. A button reaching a half-written result would be worse than none.
	if view.RunDone && ok && k.HasResult() {
		view.ResultHref = klyftResultHref(k, runID)
	}

	page := s.page(r, view.Title, "/klyfts/"+k.ID)
	page.Klyft = view

	if err := s.tmpl.Render(w, http.StatusOK, "klyft", page); err != nil {
		s.log.Error("rendering run", "klyft", k.ID, "error", err)
	}
}

// handleKlyftResult draws what a finished klyft produced.
//
// Its own page rather than a panel on the run screen: it is where the flow
// ends, a reload has to bring it back, and there is nothing to go back to.
func (s *Server) handleKlyftResult(w http.ResponseWriter, r *http.Request) {
	k, ok := s.conf().Klyft[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !s.hasCredentials(r) {
		http.Redirect(w, r, "/unlock", http.StatusSeeOther)
		return
	}

	runID := r.PathValue("run")
	rec, found := s.klyftRun(k, runID)
	if !found {
		s.renderMessage(w, r, http.StatusNotFound, "This run is gone",
			"klyft keeps a finished run for a short while, and this one has expired.",
			"The run panel keeps its own history in your browser.")
		return
	}

	// Not ready rather than missing, so this is not an error. The run page is
	// where the answer appears, and it offers the result itself once there is
	// one. Rendering anyway asserted three things that are false about a run
	// still going: that it did not finish, that it recorded nothing, and that
	// something was left half done.
	if !rec.Done() {
		http.Redirect(w, r, "/klyfts/"+k.ID+"/run/"+runID, http.StatusSeeOther)
		return
	}

	view := &web.KlyftView{
		ID:         k.ID,
		Title:      cmp.Or(rec.Title, klyftTitle(k)),
		RunID:      runID,
		IsResult:   true,
		RunDone:    true,
		RunOutcome: rec.Outcome,
		RunMessage: rec.Message,
		RunBadge:   web.BadgeClassForOutcome(rec.Outcome),
	}
	for _, d := range rec.Details {
		view.Result = append(view.Result, web.ReviewItem{Label: d.Name, Value: d.Value})
	}
	for _, st := range rec.Steps {
		view.RunSteps = append(view.RunSteps, web.RunStepView{
			Request: st.Request,
			Outcome: st.Outcome,
			Message: st.Message,
			Polls:   st.Polls,
			Elapsed: roundElapsed(st.Elapsed),
			Badge:   web.BadgeClassForOutcome(st.Outcome),
			Title:   st.Title,
			Details: st.Details,
		})
	}

	// The chrome names the klyft, the heading names this run of it. Both
	// saying the same sentence would waste the top of the screen.
	page := s.page(r, klyftTitle(k), "/klyfts/"+k.ID)
	page.Klyft = view

	if err := s.tmpl.Render(w, http.StatusOK, "klyft", page); err != nil {
		s.log.Error("rendering result", "klyft", k.ID, "error", err)
	}
}

// klyftResultHref is where a finished run's result screen lives. Built here
// rather than at each of its two call sites, so the run page's button and the
// run panel's icon cannot end up pointing at different URLs.
func klyftResultHref(k *config.Klyft, runID string) string {
	return "/klyfts/" + k.ID + "/result/" + runID
}

// klyftRun fetches a run and refuses one that belongs to something else.
//
// Not a privacy boundary, the id already is one. It stops a page stating
// something false: a request's run, or another klyft's, drawn under this
// klyft's title and its meta.
func (s *Server) klyftRun(k *config.Klyft, runID string) (*Run, bool) {
	rec, ok := s.runs.Get(runID)
	if !ok || rec.Kind != KindKlyft || rec.Request != k.ID {
		return nil, false
	}
	return rec, true
}

func roundElapsed(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return d.Round(time.Millisecond).String()
}

// runSubmit executes the submit chain, stopping at the first failure.
//
// Whatever was created stays. klyft does not attempt to undo, because a
// rollback can fail too and a half-undone flow is harder to reason about than a
// half-done one. The run panel says exactly which request failed.
func (s *Server) runSubmit(runID string, k *config.Klyft, values formValues, creds map[string]string) {
	// No deadline of its own: one ceiling here was the budget for the whole
	// chain, so a slow first step left the second almost none.
	ctx := context.Background()

	// Request blocks run again rather than trusting what the browser posted
	// back: a next free id is only true at the moment it is asked for.
	scope := s.walkKlyft(ctx, k, values, len(k.Step), creds).scope
	exec := s.executorFor(creds)

	// Named now rather than at the end: the panel is watching, and a run
	// labelled with its klyft's id until it finishes tells nobody which one it
	// was. The steps have been walked, so this reads what they collected.
	if title := s.klyftRunTitle(k, scope); title != "" {
		s.runs.Rename(runID, title)
	}

	last := &run.Result{Outcome: run.OutcomeOK}
	for i := range k.Submit {
		call := &k.Submit[i]

		target, ok := s.conf().Request[call.Use]
		if !ok {
			continue
		}
		// Recorded as skipped rather than dropped. The plan named it, so a
		// reader who saw it listed is owed an answer about what became of it.
		if s.callDisabled(call, scope) {
			s.runs.StepStarted(runID, call.Use)
			s.runs.StepFinished(runID, RunStep{
				Request: call.Use,
				Outcome: string(run.OutcomeSkipped),
				Message: "disabled",
			})
			continue
		}
		s.runs.StepStarted(runID, call.Use)
		exec.Describe = func(title string, details []run.Detail) {
			s.runs.DescribeStep(runID, call.Use, title, details)
		}

		res := exec.Do(ctx, target, call.Input, scope)
		last = res

		s.runs.StepFinished(runID, RunStep{
			Request: call.Use,
			Outcome: string(res.Outcome),
			Message: res.Message,
			Polls:   res.Polls,
			Elapsed: res.Elapsed,
			Title:   res.Title,
			Details: res.Details,
		})
		s.log.Info("submit step",
			"klyft", k.ID, "run", runID, "request", call.Use,
			"outcome", string(res.Outcome), "message", res.Message)

		if res.Outcome == run.OutcomeSkipped {
			continue
		}
		if res.Outcome != run.OutcomeOK {
			res.Message = call.Use + ": " + res.Message
			break
		}
		maps.Copy(scope, res.Outputs)
	}

	s.runs.DropPending(runID)
	s.runs.FinishKlyft(runID, last, s.klyftResult(k, exec, scope))
}

// klyftRunTitle labels the run in the panel, from meta's title when the config
// wrote one.
//
// Rendered against what the steps collected rather than what the submits
// produced, so it is on screen while the work is still going. Load refuses a
// title reading a submit output for that reason.
func (s *Server) klyftRunTitle(k *config.Klyft, scope eval.Scope) string {
	expr, ok := k.Meta[config.MetaTitle]
	if !ok || expr.IsZero() {
		return ""
	}
	text, err := s.exprCache().EvalString(string(expr), scope)
	if err != nil {
		s.log.Warn("klyft meta title", "klyft", k.ID, "error", err)
		return ""
	}
	return text
}

// klyftResult renders a klyft's own [meta] into the facts its result screen
// shows, against the scope the submits left behind.
//
// A pair that will not evaluate, or that comes out empty, is dropped, the same
// as a request's. That is what lets a config write a fact it only sometimes
// has: a submit that was skipped leaves its outputs unset, so the pairs reading
// them disappear rather than claiming something that did not happen.
func (s *Server) klyftResult(k *config.Klyft, exec *run.Executor, scope eval.Scope) []run.Detail {
	keys := k.MetaKeys()
	if len(keys) == 0 {
		return nil
	}

	out := make([]run.Detail, 0, len(keys))
	for _, name := range keys {
		text, err := s.exprCache().EvalString(string(k.Meta[name]), scope)
		if err != nil {
			s.log.Warn("klyft meta", "klyft", k.ID, "key", name, "error", err)
			continue
		}
		if text == "" {
			continue
		}
		out = append(out, run.Detail{Name: name, Value: exec.Redact(text)})
	}
	return out
}
