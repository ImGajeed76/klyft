package server

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

const unavailableReviewValue = "Unavailable"

func generatedReview(k *config.Klyft) bool {
	_, custom := k.Review.(map[string]any)
	return k.ShowsReview() && !custom
}

func (st *klyftState) addReview(group string, elements []web.ElementView, steps int) {
	start := len(st.review)
	for i := range elements {
		e := &elements[i]
		if !e.Collects || e.Name == "" {
			continue
		}
		if decisionUnavailable(e) {
			st.collectionFailed = true
		}
		st.review = append(st.review, reviewItem(e))
	}
	rows := st.review[start:]
	if steps > 1 && len(rows) > 0 && (len(rows) > 1 || rows[0].Label != group) {
		rows[0].Group = group
	}
}

func (s *Server) reviewItems(k *config.Klyft, state klyftState) []web.ReviewItem {
	rows, custom := k.Review.(map[string]any)
	if !custom {
		return state.review
	}
	out := make([]web.ReviewItem, 0, len(k.ReviewOrder))
	for _, name := range k.ReviewOrder {
		if state.unavailableRows[name] {
			out = append(out, web.ReviewItem{Label: name, Value: unavailableReviewValue})
			continue
		}
		if src, ok := rows[name].(string); ok {
			value, spans := s.proseString(src, state.scope)
			out = append(out, web.ReviewItem{Label: name, Value: value, ValueProse: spans})
		}
	}
	return out
}

func reviewItem(e *web.ElementView) web.ReviewItem {
	if decisionUnavailable(e) {
		return web.ReviewItem{Label: elementLabel(e), Value: unavailableReviewValue}
	}
	value := e.Value
	switch e.Kind {
	case string(config.ElementMultiselect), string(config.ElementSelect), string(config.ElementRadio):
		var selected []string
		for _, o := range e.Options {
			if o.Selected {
				selected = append(selected, o.Label)
			}
		}
		value = strings.Join(selected, ", ")
	case string(config.ElementToggle):
		value = "No"
		if e.Checked {
			value = "Yes"
		}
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

	values, from, _, err := formState(w, r)
	if err != nil {
		// Before anything is started. A submit is the one place a klyft writes,
		// and firing it on answers klyft could not read would run it with none.
		s.answersTooLarge(w)
		return
	}

	if _, missing := s.klyftInputs(k, values); missing != "" {
		http.Error(w, "missing required input "+missing, http.StatusBadRequest)
		return
	}
	// Revalidate the steps leading to Run, including the one it came from.
	creds := s.credentials(r)
	walked := s.walkKlyft(r.Context(), k, values, submitTarget(k, from), creds)
	// A debounced edit or a fresh collection result can change the
	// final step or prompt after the browser displayed it. Ask again
	// using this walk, including any validation errors.
	step := walked.landingStep(k)
	// A reload can replace the last input step with review at the
	// very same index. Only the review page carries this marker.
	stepChanged := from != step || k.ShowsReview() && r.PostForm.Get(reviewField) != "1"
	for _, index := range walked.skipped {
		if values.Has(shownField(index)) {
			stepChanged = true
		}
	}
	if walked.index >= 0 || stepChanged || walked.collectionFailed || r.PostForm.Get(confirmationField) != walked.confirmationID() {
		walked.submitChanged = walked.bad.Step < 0
		s.renderKlyft(w, r, k, values, step, walked)
		return
	}

	runID, err := newRunID()
	if err != nil {
		http.Error(w, "could not start a run", http.StatusInternalServerError)
		return
	}

	s.runs.StartKlyft(runID, k, repeatKlyftHref(k, values))

	// Detached from the request context: the flow outlives the click that
	// started it, and abandoning it because the browser navigated away would
	// leave an operation half done upstream.
	var owner string
	if k.HasOneTime() {
		owner = ensureResultOwner(w, r)
	}
	go s.runSubmit(context.WithoutCancel(r.Context()), runID, k, walked.scope, creds, owner)

	// The run panel follows every run, however it was started, so the trigger
	// goes out here as well as the screen. Without it a submit would be the one
	// kind of run with no history.
	w.Header().Set("HX-Trigger", runStartedTrigger(runID, k.ID, KindKlyft))

	// The response is the running screen, not a status code. A submit takes the
	// user somewhere: there is nothing more to fill in, Back and Run would both
	// be wrong, and what they need now is to watch it happen.
	s.renderRun(w, r, k, runID)
}

// Only carry explicit launch parameters. Resolved defaults can contain
// environment values, and the collected scope includes the form answers.
func repeatKlyftHref(k *config.Klyft, values formValues) string {
	query := url.Values{}
	for _, name := range k.InputOrder {
		if values.Has(inputPrefix + name) {
			query.Set(name, values.One(inputPrefix+name))
		} else if k.Input[name].Required && !k.Input[name].AnswersItself() {
			return ""
		}
	}
	path := "/klyfts/" + routeID(k.ID)
	if len(query) == 0 {
		return path
	}
	return path + "?" + query.Encode()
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
		ID:      routeID(k.ID),
		Title:   klyftTitle(k),
		RunID:   runID,
		Running: true,
	}

	rec, ok := s.klyftRun(k, runID)
	if !ok {
		// A state of its own, not a 404 and not a failure. This page is polled
		// by htmx, which does not swap a 4xx: the spinner would keep turning
		// and the panel would record the error page as a run. Drawn as a
		// failure it claimed the work went wrong, which klyft cannot know.
		view.RunDone = true
		view.RunGone = true
		view.RepeatHref = repeatKlyftHref(k, nil)
	} else {
		view.RunDone = rec.Done()
		view.RunOutcome = rec.Outcome
		view.RunMessage = rec.Message
		view.RunSteps = runStepViews(rec.Steps)
		view.ResultHref = s.resultHref(rec)
		view.RepeatHref = rec.repeatHref
	}

	// Even moving the spinner to a new parent can restart its animation.
	// While polling, leave the heading mounted and replace just the list.
	// The first render and every terminal state still swap the whole page.
	if !view.RunDone && r.Method == http.MethodGet && r.Header.Get("HX-Trigger") == "run-steps" {
		w.Header().Set("HX-Retarget", "#run-steps")
		w.Header().Set("HX-Reselect", "#run-steps")
	}

	page := s.page(r, view.Title, "/klyfts/"+view.ID)
	page.Klyft = view

	if err := s.tmpl.Render(w, http.StatusOK, "klyft", page); err != nil {
		s.log.Error("rendering run", "klyft", k.ID, "error", err)
	}
}

// handleKlyftResult draws what a finished klyft produced.
//
// Its own page rather than a panel on the run screen: it is where the flow
// ends, a reload has to bring it back, and there is nothing to go back to.
//
// No unlock: unlock is what lets klyft call the upstream, and this reads a run
// addressed by an unguessable id without calling anything. The run screen
// answers without one for the same reason.
func (s *Server) handleKlyftResult(w http.ResponseWriter, r *http.Request) {
	k, ok := s.conf().Klyft[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	runID := r.PathValue("run")
	rec, found := s.klyftRun(k, runID)
	if !found {
		s.runGone(w, r)
		return
	}

	if !rec.hasResult {
		s.renderMessage(w, r, http.StatusNotFound, "This klyft records no result",
			"Its config declares no [meta] keys besides a title, so there is nothing to show.",
			"The run screen has what happened.")
		return
	}

	// A run still going has no result yet, which is not an error: the run page
	// shows the progress and offers the result once there is one.
	if !rec.Done() {
		http.Redirect(w, r, "/klyfts/"+routeID(k.ID)+"/run/"+runID, http.StatusSeeOther)
		return
	}

	// The top bar already names the klyft, so a run that was never renamed would
	// spend the top of the page saying one thing twice. klyft's own word for the
	// screen goes there instead.
	heading := "Result"
	if rec.Named {
		heading = rec.Title
	}

	view := &web.KlyftView{
		ID:         routeID(k.ID),
		Title:      heading,
		RunID:      runID,
		IsResult:   true,
		RepeatHref: rec.repeatHref,
		RunDone:    true,
		RunOutcome: rec.Outcome,
		RunMessage: rec.Message,
		RunBadge:   web.BadgeClassForOutcome(rec.Outcome),
	}
	for _, d := range rec.Details {
		view.Result = append(view.Result, web.ReviewItem{Label: d.Name, Value: d.Value, Copy: slices.Contains(rec.copyFields, d.Name)})
	}
	view.OneTime = s.runs.privateFields(runID, resultOwner(r))
	view.RunSteps = runStepViews(rec.Steps)

	page := s.page(r, klyftTitle(k), "/klyfts/"+view.ID)
	page.Klyft = view

	if err := s.tmpl.Render(w, http.StatusOK, "klyft", page); err != nil {
		s.log.Error("rendering result", "klyft", k.ID, "error", err)
	}
}

// runGone is the answer when a run id names nothing this klyft has: swept after
// its TTL, lost to a restart, or belonging to something else.
func (s *Server) runGone(w http.ResponseWriter, r *http.Request) {
	s.renderMessage(w, r, http.StatusNotFound, "This run is gone",
		"klyft holds a finished run for a short while. This one is no longer held:\n"+
			"it may have expired, the server may have restarted since, or it may\n"+
			"belong to another klyft.",
		"The run panel keeps its own history in your browser.")
}

// resultHref is where a run's result screen lives, or "" when it has none:
// still going, not a klyft, or a klyft that declared nothing to show.
//
// One rule for both callers: the run page and the run panel each ask whether to
// offer the screen.
func (s *Server) resultHref(rec *Run) string {
	if !rec.Done() || rec.Kind != KindKlyft {
		return ""
	}
	k, ok := s.conf().Klyft[rec.Request]
	if !ok || !rec.hasResult {
		return ""
	}
	return klyftResultHref(k, rec.ID)
}

// klyftResultPrefix begins every result screen's address. Written once because
// the panel checks for it: a link it draws has to be one klyft wrote.
const klyftResultPrefix = "/klyfts/"

// klyftResultHref is where a finished run's result screen lives.
func klyftResultHref(k *config.Klyft, runID string) string {
	return klyftResultPrefix + routeID(k.ID) + "/result/" + runID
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

// runStepViews is the plan as both screens draw it.
func runStepViews(steps []RunStep) []web.RunStepView {
	out := make([]web.RunStepView, 0, len(steps))
	for _, st := range steps {
		out = append(out, web.RunStepView{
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
	return out
}

func roundElapsed(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return d.Round(time.Millisecond).String()
}

// runSubmit executes the submit chain, following the on_error policy of each call.
//
// Whatever was created stays. klyft does not attempt to undo, because a
// rollback can fail too and a half-undone flow is harder to reason about than a
// half-done one. The run panel says exactly which request failed.
func (s *Server) runSubmit(ctx context.Context, runID string, k *config.Klyft, scope eval.Scope, creds map[string]string, owner string) {
	// No deadline of its own: one ceiling here was the budget for the whole
	// chain, so a slow first step left the second almost none.

	exec := s.executorFor(creds)

	// Named now rather than at the end: the panel is watching, and the klyft's
	// own name does not say which run this is. The steps have been walked, so
	// this reads what they collected.
	if title := exec.RenderTitle(k.Meta, scope); title != "" {
		s.runs.Rename(runID, title)
	}

	exec.Submitting = true
	private := &privateResults{owner: owner}
	last := &run.Result{Outcome: run.OutcomeOK}
	var failure *run.Result
	succeeded := false
	for _, ref := range k.Submission {
		if ref.Kind == config.BlockCompute {
			s.compute(bindings{values: scope}, ref, k.Compute)
			continue
		}
		i := ref.Index
		call := &k.Submit[i]

		target, ok := s.conf().Request[call.Use]
		if call.Target != nil {
			target = call.Target
			ok = true
		}
		if !ok {
			continue
		}
		// Recorded as skipped rather than dropped. The plan named it, so a
		// reader who saw it listed is owed an answer about what became of it.
		if s.callDisabled(call, scope) {
			s.runs.StepStarted(runID, call.Use)
			s.runs.StepFinished(runID, RunStep{
				Request: call.Use,
				Title:   exec.SkippedTitle(target, call.Input, scope),
				Outcome: string(run.OutcomeSkipped),
				Message: "This step was disabled for this run.",
			})
			continue
		}
		s.runs.StepStarted(runID, call.Use)
		exec.Describe = func(title string, details []run.Detail) {
			s.runs.DescribeStep(runID, call.Use, title, details)
		}

		res := exec.Do(ctx, target, call.Input, scope)
		// A skip is the request declining to run, not a verdict on the chain,
		// which is what the call site's own `disabled` already assumes.
		skipped := res.Outcome == run.OutcomeSkipped
		if !skipped {
			last = res
		}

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

		if skipped {
			continue
		}
		if res.Outcome != run.OutcomeOK {
			res.Message = call.Use + ": " + res.Message
			failure = res
			if call.OnError == "continue" {
				continue
			}
			break
		}
		succeeded = true
		private.collect(call, res)
		maps.Copy(scope, res.Outputs)
	}

	if failure != nil {
		last = failure
		if succeeded {
			last.Outcome = run.OutcomePartial
		}
	}
	s.runs.DropPending(runID)
	s.runs.keepPrivate(runID, private)
	s.runs.FinishKlyft(runID, last, exec.RenderDetails(k.Meta, k.MetaKeys(), scope))
}
