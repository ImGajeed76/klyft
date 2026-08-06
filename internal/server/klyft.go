package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

// stepField is the hidden input naming which step the browser is on.
const stepField = "_step"

// handleKlyft renders a klyft's current step.
//
// State lives in the browser, posted back each time, so klyft keeps its promise
// of having no database and no session. The tradeoff is that closing the tab
// loses a half-finished klyft, which is the honest cost of that promise.
func (s *Server) handleKlyft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	k, ok := s.conf().Klyft[id]
	if !ok {
		s.renderMessage(w, r, http.StatusNotFound, "No such klyft",
			"There is no klyft called "+id+".",
			"Check the sidebar entry in klyft.toml, or the file name under klyfts/.")
		return
	}
	if !s.hasCredentials(r) {
		http.Redirect(w, r, "/unlock", http.StatusSeeOther)
		return
	}

	values, from, to := s.formState(r)

	// Going forward is the only direction that has to be earned. Back must
	// always work, or a mistake three steps ago becomes a dead end.
	if to > from {
		if bad := s.firstIncompleteStep(r, k, values, from); bad.Step >= 0 {
			s.renderKlyft(w, r, k, values, bad.Step, bad)
			return
		}
	}
	s.renderKlyft(w, r, k, values, to, noComplaint)
}

// formState reads what the browser has collected so far.
//
// from is where the browser is, to is where Next or Back is asking to go. The
// direction of travel is what lets a step be checked before it is left.
func (s *Server) formState(r *http.Request) (values formValues, from, to int) {
	values = make(formValues)

	if err := r.ParseForm(); err != nil {
		return values, 0, 0
	}
	for name, posted := range r.Form {
		if name == stepField || len(posted) == 0 {
			continue
		}
		// Every value, not one. Which of them matters is the control's
		// business, not this loop's: see formValues.
		values.Set(name, posted...)
	}
	// The hidden input is posted before the button, so the first _step is where
	// the browser is and the last is where it wants to go. On the very first GET
	// there is neither, and both stay at zero.
	if posted := r.Form[stepField]; len(posted) > 0 {
		from = atoiOr(posted[0], 0)
		to = atoiOr(posted[len(posted)-1], from)
	}
	// A row button opening a klyft passes context in the query string.
	for name := range r.URL.Query() {
		if !values.Has(name) {
			values.Set(name, r.URL.Query().Get(name))
		}
	}
	return values, from, to
}

// complaint names one control that is not ready, and why.
//
// Carries the field name alongside the message, so the message lands on the
// control rather than in a banner above it.
type complaint struct {
	Step  int
	Field string
	Why   string
}

// noComplaint is the nothing-is-wrong value. Step -1 rather than 0, because 0 is
// a real step.
var noComplaint = complaint{Step: -1}

// firstIncompleteStep finds the earliest form step at or before limit that is
// not ready to be left.
//
// htmx posts rather than submitting natively, and anything can post here, so
// the browser's attributes are not a check.
func (s *Server) firstIncompleteStep(
	r *http.Request, k *config.Klyft, values formValues, limit int,
) complaint {
	return s.checkKlyft(r.Context(), k, values, limit, s.credentials(r))
}

// elementComplaint says what is wrong with one control, or nothing.
//
// The config author's own message is preferred over anything klyft could invent:
// they know why the rule exists, and "1 to 8 cores" beats "invalid value".
func elementComplaint(e *web.ElementView) string {
	switch {
	case e.Invalid && e.Message != "":
		return e.Message
	case e.Invalid:
		return "Not valid."
	case e.Required && e.Value == "":
		label := e.Label
		if label == "" {
			label = e.Name
		}
		return label + " is required."
	}
	return ""
}

// renderKlyft draws one step of a klyft.
func (s *Server) renderKlyft(
	w http.ResponseWriter, r *http.Request,
	k *config.Klyft, values formValues, step int, bad complaint,
) {
	steps := s.klyftSteps(k)
	if step >= len(steps) {
		step = len(steps) - 1
	}
	if step < 0 {
		step = 0
	}

	walked := s.walkKlyft(r.Context(), k, values, step, s.credentials(r))

	view := &web.KlyftView{
		ID:        k.ID,
		Title:     klyftTitle(k),
		Current:   step,
		CanSubmit: true,
	}
	for i, st := range steps {
		view.Steps = append(view.Steps, web.StepMarker{
			Title: st.title,
			Done:  i < step,
			Here:  i == step,
		})
	}

	// onScreen names the values this step renders a control for. Those must not
	// also be carried as hidden inputs: a form with two controls of the same
	// name posts both, the stale hidden one is read first, and the visible
	// control can then never change anything.
	onScreen := make(map[string]bool)

	if steps[step].review {
		view.IsReview = true
		view.Review = s.reviewItems(k, values)
	} else {
		view.Elements = walked.elements
		for i := range view.Elements {
			e := &view.Elements[i]
			e.SetPostTo("/klyfts/" + k.ID)
			if e.Name != "" {
				onScreen[e.Name] = true
			}
			// The same predicate that gates Next, so a step cannot offer Submit
			// while holding a value it would refuse to move past.
			if elementComplaint(e) != "" {
				view.CanSubmit = false
			}
			// An empty required field says nothing on its own, which is right
			// when someone has only just arrived at the step. Once they have
			// tried to leave it, silence is the wrong answer.
			if bad.Field != "" && e.Name == bad.Field {
				e.Invalid = true
				e.Message = bad.Why
			}
		}
	}
	view.Values = hiddenValues(values, onScreen)

	page := s.page(r, view.Title, "/klyfts/"+k.ID)
	page.Klyft = view

	if err := s.tmpl.Render(w, http.StatusOK, "klyft", page); err != nil {
		s.log.Error("rendering klyft", "klyft", k.ID, "error", err)
	}
}

// stepScope is everything a step's form may read.
//
// Only what the step wired, never the klyft's whole scope. A form declares an
// [input] block, and that block is a parameter list: if a step does not pass a
// name, the form does not have it, the same way a request does not receive an
// input nobody supplied.
//
// The alternative, letting a form see whatever earlier steps happened to
// collect, makes a form depend on names it never declared. It works until
// someone reuses the form from another klyft, or renames a field two steps
// back, and then it fails somewhere else entirely with nothing pointing at the
// cause.
func (s *Server) stepScope(step klyftStep, outer eval.Scope) eval.Scope {
	scope := make(eval.Scope, len(step.wiring))
	for name, expr := range step.wiring {
		v, err := s.exprCache().Eval(string(expr), outer)
		if err != nil {
			s.log.Warn("step input", "input", name, "error", err)
			continue
		}
		scope[name] = v
	}
	return scope
}

// klyftStep is one page of the flow, either a form or the generated review.
type klyftStep struct {
	title  string
	form   *config.Form
	review bool

	// wiring is the step's [step.input] block: the only way a value reaches
	// this form. Nothing is inherited from the surrounding scope.
	wiring map[string]config.Expr
}

// klyftSteps expands a klyft's declared steps, appending the generated review.
//
// Review is generated rather than authored, so no klyft has to hand-write a
// summary form and none can forget one.
func (s *Server) klyftSteps(k *config.Klyft) []klyftStep {
	out := make([]klyftStep, 0, len(k.Step)+1)
	for i := range k.Step {
		out = append(out, klyftStep{
			title:  stepTitle(&k.Step[i], i),
			form:   s.conf().Form[k.Step[i].Form],
			wiring: k.Step[i].Input,
		})
	}
	if k.ShowsReview() || len(out) == 0 {
		out = append(out, klyftStep{title: "Review", review: true})
	}
	return out
}

func stepTitle(s *config.Step, i int) string {
	if s.Title != "" {
		return s.Title
	}
	return "Step " + strconv.Itoa(i+1)
}

func klyftTitle(k *config.Klyft) string {
	if k.Title != "" {
		return k.Title
	}
	return k.ID
}

// klyftState is what one pass over a klyft produced.
type klyftState struct {
	// scope is what the klyft has collected: the outputs of the steps behind
	// the limit, and of every request block the walk reached.
	scope eval.Scope
	// elements are the controls of the step the walk stopped at.
	elements []web.ElementView
	// bad is the earliest step not ready to be left, or noComplaint.
	bad complaint
}

// walkBlocks runs a klyft's blocks in document order, up to and including the
// step at limit, calling onStep for each step it reaches.
//
// Only reads happen here. Writes live in submit.
func (s *Server) walkBlocks(
	ctx context.Context, k *config.Klyft, limit int, creds map[string]string,
	onStep func(st klyftStep, index int, scope eval.Scope),
) eval.Scope {
	scope := eval.Scope{}
	steps := s.klyftSteps(k)
	exec := s.executorFor(creds)

	seen := 0
	for _, ref := range k.Blocks {
		switch ref.Kind {
		case config.BlockRequest:
			if ref.Index >= len(k.Request) {
				continue
			}
			call := &k.Request[ref.Index]
			target, ok := s.conf().Request[call.Use]
			if !ok || !target.IsSafe() || s.callDisabled(call, scope) {
				continue
			}
			res := exec.Do(ctx, target, call.Input, scope)
			for name, v := range res.Outputs {
				scope[name] = v
			}

		case config.BlockStep:
			if seen > limit || seen >= len(steps) {
				return scope
			}
			onStep(steps[seen], seen, scope)
			// Stop at the step, not after it. A request block below it is
			// declared for the steps that follow, and running it here would
			// fetch on a value nobody has chosen yet.
			if seen == limit {
				return scope
			}
			seen++
		}
	}
	return scope
}

// walkKlyft collects what the step at limit needs to be drawn.
//
// A step already behind the reader is not drawn: its controls are answered, so
// what it handed back is read from what the browser posted. Drawing it would
// re-run its form's requests on every keystroke.
func (s *Server) walkKlyft(
	ctx context.Context, k *config.Klyft, values formValues, limit int, creds map[string]string,
) klyftState {
	state := klyftState{bad: noComplaint}

	state.scope = s.walkBlocks(ctx, k, limit, creds,
		func(st klyftStep, index int, scope eval.Scope) {
			wired := s.stepScope(st, scope)

			if index < limit && !s.outputsNeedRequests(st.form) {
				mergeScope(scope, s.formOutputs(st.form, s.answeredScope(st.form, values, wired)))
				return
			}

			elements, local := s.buildElements(st.form, values, wired, creds)
			if index == limit {
				state.elements = elements
				return
			}
			mergeScope(scope, s.formOutputs(st.form, local))
		})
	return state
}

// checkKlyft finds the earliest step up to limit that is not ready to be left.
//
// Every step is drawn, because a complaint is what drawing one produces. That
// is the cost of holding no server state, and it is paid on Next and submit
// rather than on every keystroke.
func (s *Server) checkKlyft(
	ctx context.Context, k *config.Klyft, values formValues, limit int, creds map[string]string,
) complaint {
	bad := noComplaint

	s.walkBlocks(ctx, k, limit, creds, func(st klyftStep, index int, scope eval.Scope) {
		elements, local := s.buildElements(st.form, values, s.stepScope(st, scope), creds)

		if bad.Step < 0 {
			for i := range elements {
				if why := elementComplaint(&elements[i]); why != "" {
					bad = complaint{Step: index, Field: elements[i].Name, Why: why}
					break
				}
			}
		}
		// Not the step at limit: it is still being filled in, so it has not
		// handed anything back yet.
		if index < limit {
			mergeScope(scope, s.formOutputs(st.form, local))
		}
	})
	return bad
}

func mergeScope(into, from eval.Scope) {
	for name, v := range from {
		into[name] = v
	}
}

// outputsNeedRequests reports whether a form's [output] reads a name one of its
// own request blocks produces, which is the only reason to draw a step whose
// controls are already answered.
func (s *Server) outputsNeedRequests(form *config.Form) bool {
	if form == nil || len(form.Output) == 0 || len(form.Request) == 0 {
		return false
	}

	produced := make(map[string]bool)
	for i := range form.Request {
		if target, ok := s.conf().Request[form.Request[i].Use]; ok {
			for name := range target.Output {
				produced[name] = true
			}
		}
	}

	for _, expr := range form.Output {
		t, err := s.exprCache().Get(string(expr))
		if err != nil {
			// Unreadable here means unreadable everywhere, and guessing cheap
			// would drop a value silently.
			return true
		}
		for _, dep := range t.Deps() {
			if produced[dep] {
				return true
			}
		}
	}
	return false
}

// answeredScope reads a form's values back from what the browser posted,
// without drawing the form.
func (s *Server) answeredScope(form *config.Form, values formValues, wired eval.Scope) eval.Scope {
	local := make(eval.Scope, len(wired)+len(form.Element))
	mergeScope(local, wired)

	for i := range form.Element {
		e := &form.Element[i]
		if !e.Type.CollectsValue() || e.Name == "" {
			continue
		}
		one := values.One(e.Name)
		if !values.Has(e.Name) && !e.Default.IsZero() {
			one = s.text(e.Default, local)
		}
		local[e.Name] = elementValue(e.Type, values.All(e.Name), one)
	}
	return local
}

// formOutputs evaluates what a form hands back to its klyft.
func (s *Server) formOutputs(form *config.Form, local eval.Scope) eval.Scope {
	if form == nil {
		return nil
	}
	out := make(eval.Scope, len(form.Output))
	for name, expr := range form.Output {
		v, err := s.exprCache().Eval(string(expr), local)
		if err != nil {
			s.log.Warn("form output", "form", form.ID, "output", name, "error", err)
			continue
		}
		out[name] = v
	}
	return out
}

// hiddenValues carries values collected on earlier steps, skipping any the
// current step renders a control for.
//
// Sorted so the markup is stable between renders and a diff of two pages means
// something.
func hiddenValues(values formValues, onScreen map[string]bool) []web.HiddenValue {
	var out []web.HiddenValue
	for _, name := range values.Names() {
		if onScreen[name] {
			continue
		}
		// One input per value, not per name. A multiselect carrying three
		// choices needs three hidden inputs, or two of them are dropped the
		// moment the flow moves to the next step.
		for _, v := range values.All(name) {
			out = append(out, web.HiddenValue{Name: name, Value: v})
		}
	}
	return out
}

// reviewItems lists what has been collected, labelled the way the forms did.
//
// Secret elements are marked rather than shown, so a token pasted three steps
// ago does not appear in plain text on the confirmation screen.
func (s *Server) reviewItems(k *config.Klyft, values formValues) []web.ReviewItem {
	var out []web.ReviewItem

	for i := range k.Step {
		form, ok := s.conf().Form[k.Step[i].Form]
		if !ok {
			continue
		}
		for _, ref := range form.Blocks {
			if ref.Kind != config.BlockElement || ref.Index >= len(form.Element) {
				continue
			}
			e := &form.Element[ref.Index]
			if !e.Type.CollectsValue() || e.Name == "" {
				continue
			}
			label := e.Label
			if label == "" {
				label = e.Name
			}
			out = append(out, web.ReviewItem{
				Label:  label,
				Value:  reviewValue(e, values),
				Secret: e.Type == config.ElementSecret,
			})
		}
	}
	return out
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
		s.renderKlyft(w, r, k, values, bad.Step, bad)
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
	s.runs.Start(runID, k.ID, plan)

	// Detached from the request context: the flow outlives the click that
	// started it, and abandoning it because the browser navigated away would
	// leave an operation half done upstream.
	go s.runSubmit(runID, k, values, creds)

	// The run panel follows every run, however it was started, so the trigger
	// goes out here as well as the screen. Without it a submit would be the one
	// kind of run with no history.
	w.Header().Set("HX-Trigger",
		`{"klyft:run-started":{"`+fieldID+`":"`+runID+`","`+fieldRequest+`":"`+k.ID+`"}}`)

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

	rec, ok := s.runs.Get(runID)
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

	page := s.page(r, view.Title, "/klyfts/"+k.ID)
	page.Klyft = view

	if err := s.tmpl.Render(w, http.StatusOK, "klyft", page); err != nil {
		s.log.Error("rendering run", "klyft", k.ID, "error", err)
	}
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
		for name, v := range res.Outputs {
			scope[name] = v
		}
	}

	s.runs.DropPending(runID)
	s.runs.Finish(runID, last)
}

// reviewValue renders one collected value for the review step.
//
// Only a multiselect joins its values. Everything else takes the single
// effective one, because a toggle posts a hidden companion before its box and
// joining both reads as ", true".
func reviewValue(e *config.Element, values formValues) string {
	if e.Type == config.ElementMultiselect {
		return strings.Join(values.All(e.Name), ", ")
	}
	return values.One(e.Name)
}
