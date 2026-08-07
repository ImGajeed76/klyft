package server

import (
	"context"
	"maps"
	"net/http"
	"os"
	"slices"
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
			s.renderKlyft(w, r, k, values, bad.Step, false, bad)
			return
		}
	}
	s.renderKlyft(w, r, k, values, to, to < from, noComplaint)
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
	// The posted body only. r.Form merges the query into it, and a klyft opened
	// from a row button carries its prefill there under bare names, which match
	// no control and would ride along as hidden inputs on every page of the flow.
	for name, posted := range r.PostForm {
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
	// A row button opening a klyft passes context in the query string. Stored
	// under step 0's prefix, because a link always opens the first step.
	query := r.URL.Query()
	for name := range query {
		field := fieldName(fieldPrefix(0), name)
		if !values.Has(field) {
			values.Set(field, query.Get(name))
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
		return elementLabel(e) + " is required."
	}
	return ""
}

// renderKlyft draws one step of a klyft.
//
// back decides which way a disabled step sends the reader; see landOn.
func (s *Server) renderKlyft(
	w http.ResponseWriter, r *http.Request,
	k *config.Klyft, values formValues, step int, back bool, bad complaint,
) {
	steps := s.klyftSteps(k)
	if step >= len(steps) {
		step = len(steps) - 1
	}
	if step < 0 {
		step = 0
	}

	creds := s.credentials(r)

	view := &web.KlyftView{
		ID:    k.ID,
		Title: klyftTitle(k),
	}

	// onScreen names the values this step renders a control for. Those must not
	// also be carried as hidden inputs: a form with two controls of the same
	// name posts both, the stale hidden one is read first, and the visible
	// control can then never change anything.
	onScreen := make(map[string]bool)

	// The review needs no walk to reach it: reviewItems does its own.
	var walked klyftState
	if !steps[step].review {
		walked = s.walkKlyft(r.Context(), k, values, step, creds)
		step = s.landOn(r.Context(), k, values, creds, step, back, &walked)
	}
	if steps[step].review {
		view.IsReview = true
		view.Review, walked = s.reviewItems(r.Context(), k, values, creds)
	}
	view.Submits = isLastStep(steps, walked, step)

	view.Current = step
	for i, st := range steps {
		// Drop what the walk found disabled. Anything it never reached stays,
		// since it may still be shown.
		if slices.Contains(walked.skipped, i) {
			continue
		}
		view.Steps = append(view.Steps, web.StepMarker{
			Title: st.title,
			Done:  i < step,
			Here:  i == step,
		})
	}

	if !view.IsReview {
		view.Elements = walked.elements
		for i := range view.Elements {
			e := &view.Elements[i]
			e.SetPostTo("/klyfts/" + k.ID)
			if e.Field != "" {
				onScreen[e.Field] = true
			}
			// An empty required field says nothing on its own, which is right
			// when someone has only just arrived at the step. Once they have
			// tried to leave it, silence is the wrong answer.
			if bad.Field != "" && e.Field == bad.Field {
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

// isLastStep reports whether the flow ends here, and so whether this step
// carries Run instead of Next.
//
// The review is always the end. Without one the end is the last step anyone can
// reach, which is not the last declared step when the ones after it are
// disabled.
func isLastStep(steps []klyftStep, walked klyftState, step int) bool {
	if steps[step].review {
		return true
	}
	for _, reached := range walked.reached {
		if reached > step {
			return false
		}
	}
	return !steps[len(steps)-1].review
}

// landOn resolves which step is actually drawn.
//
// A walk stops at the first enabled step at or after the one asked for, so a
// disabled step already sends a reader forward. Going back it has to send them
// the other way instead, which needs a second walk because the first one drew
// the wrong step.
func (s *Server) landOn(
	ctx context.Context, k *config.Klyft, values formValues, creds map[string]string,
	want int, back bool, walked *klyftState,
) int {
	if walked.index == want {
		return want
	}

	if back {
		if before, ok := walked.before(want); ok {
			*walked = s.walkKlyft(ctx, k, values, before, creds)
			return before
		}
	}
	if walked.index >= 0 {
		return walked.index
	}

	// Nothing was drawn, so every step from here on is disabled: fall back to
	// the review, or to the last step anyone got to.
	steps := s.klyftSteps(k)
	if last := len(steps) - 1; steps[last].review {
		return last
	}
	if n := len(walked.reached); n > 0 {
		return walked.reached[n-1]
	}
	return 0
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
	if step.form == nil {
		return eval.Scope{}
	}

	scope := make(eval.Scope, len(step.form.Input))
	// One pass in name order, the same shape as run.Builder.resolveInputs. A
	// name is settled once, so a default reads the siblings settled before it
	// and nothing else, which is what load checks against. Wiring the step in
	// first instead would let a default read a sibling that sorts after it, and
	// only when the caller happened to wire that one, so the same form file
	// would answer differently per klyft.
	for _, name := range slices.Sorted(maps.Keys(step.form.Input)) {
		scope[name] = s.resolveStepInput(name, step.form.Input[name], step.wiring[name], outer, scope)
	}
	return scope
}

// resolveStepInput finds one of a form's inputs, in the order of authority a
// request uses: a fixed value, then what the step wired, then the environment,
// then the declared default.
//
// Wiring is evaluated against the klyft's scope and everything else against the
// form's own, because a form receives only what its step hands over.
func (s *Server) resolveStepInput(
	name string, decl config.InputDecl, wired config.Expr, outer, own eval.Scope,
) any {
	switch {
	case !decl.Value.IsZero():
		return s.evalIn(name, decl.Value, own)

	case !wired.IsZero():
		v, err := s.exprCache().Eval(string(wired), outer)
		if err != nil {
			s.log.Warn("step input", "input", name, "error", err)
			return nil
		}
		return v

	case decl.Env != "":
		if v, ok := os.LookupEnv(decl.Env); ok {
			return v
		}
		if decl.Default.IsZero() {
			// Empty rather than unset, so a form and a request answer an unset
			// variable the same way and `{{ x == '' }}` means the same in both.
			return ""
		}
		return s.evalIn(name, decl.Default, own)

	case !decl.Default.IsZero():
		return s.evalIn(name, decl.Default, own)

	default:
		return nil
	}
}

// evalIn resolves one of a form's own answers, keeping a plain TOML value's
// type and evaluating an expression over what the step wired.
func (s *Server) evalIn(name string, v config.Value, scope eval.Scope) any {
	if !v.IsExpr() {
		return v.Literal
	}
	out, err := s.exprCache().Eval(string(v.Expr), scope)
	if err != nil {
		s.log.Warn("form input", "input", name, "error", err)
		return nil
	}
	return out
}

// klyftStep is one page of the flow, either a form or the generated review.
type klyftStep struct {
	title  string
	form   *config.Form
	review bool

	// disabled is read against the klyft's scope at that point, so it can depend
	// on what earlier steps handed back.
	disabled config.Expr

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
			title:    stepTitle(&k.Step[i], i),
			form:     s.conf().Form[k.Step[i].Form],
			wiring:   k.Step[i].Input,
			disabled: k.Step[i].Disabled,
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
	// scope is what the klyft has collected: every step's outputs, and every
	// request block the walk reached.
	scope eval.Scope
	// elements are the controls of the step the walk stopped at.
	elements []web.ElementView
	// index is where the walk landed: the first enabled step at or after the one
	// asked for, or -1 if it never landed.
	index int
	// reached and skipped are the enabled and disabled step indices, for every
	// step the blocks named, not only those up to the drawn one.
	reached []int
	skipped []int
}

// before returns the last enabled step before index, which is where Back goes
// when the step it asked for is disabled.
func (st klyftState) before(index int) (int, bool) {
	for i := len(st.reached) - 1; i >= 0; i-- {
		if st.reached[i] < index {
			return st.reached[i], true
		}
	}
	return 0, false
}

// walkBlocks runs a klyft's blocks in document order, calling onStep for each
// step it reaches up to the one at limit.
//
// It scans past that step to find which later ones are disabled, so the stepper
// can drop them at once. Nothing past the drawn step may fetch: those requests
// are declared for steps nobody has filled in.
//
// Only reads happen here. Writes live in submit.
func (s *Server) walkBlocks(
	ctx context.Context, k *config.Klyft, limit int, creds map[string]string,
	onStep func(st klyftStep, index int, scope eval.Scope, ahead bool),
) (eval.Scope, walkTrail) {
	scope := eval.Scope{}
	steps := s.klyftSteps(k)
	exec := s.executorFor(creds)

	trail := walkTrail{landed: -1}
	seen := 0
	for _, ref := range k.Blocks {
		switch ref.Kind {
		case config.BlockRequest:
			if trail.landed >= 0 || ref.Index >= len(k.Request) {
				continue
			}
			s.runReadBlock(ctx, exec, &k.Request[ref.Index], scope)

		case config.BlockStep:
			if seen >= len(steps) {
				return scope, trail
			}
			// A disabled step keeps its index. Renumbering the steps after it
			// would rebind every stored answer to a different control, because
			// a value is posted under the step it belongs to.
			if s.stepDisabled(steps[seen], scope) {
				trail.skipped = append(trail.skipped, seen)
				seen++
				continue
			}
			trail.reached = append(trail.reached, seen)
			onStep(steps[seen], seen, scope, trail.landed >= 0)
			if trail.landed < 0 && seen >= limit {
				trail.landed = seen
			}
			seen++
		}
	}
	return scope, trail
}

type walkTrail struct {
	// landed is the step that got drawn: the first enabled one at or after the
	// limit, or -1 if the blocks ran out first.
	landed  int
	reached []int
	skipped []int
}

// stepDisabled reads a step's disabled expression. An unreadable one does not
// hide the step: losing a step silently is worse than showing one too many.
func (s *Server) stepDisabled(st klyftStep, scope eval.Scope) bool {
	if st.disabled.IsZero() {
		return false
	}
	off, err := s.exprCache().EvalBool(string(st.disabled), scope)
	if err != nil {
		s.log.Warn("step disabled", "step", st.title, "error", err)
		return false
	}
	return off
}

// walkKlyft collects what the step at limit needs to be drawn.
//
// A step already behind the reader is not drawn: its controls are answered, so
// what it handed back is read from what the browser posted. Drawing it would
// re-run its form's requests on every keystroke.
func (s *Server) walkKlyft(
	ctx context.Context, k *config.Klyft, values formValues, limit int, creds map[string]string,
) klyftState {
	var state klyftState

	var trail walkTrail
	state.scope, trail = s.walkBlocks(ctx, k, limit, creds,
		func(st klyftStep, index int, scope eval.Scope, ahead bool) {
			wired := s.stepScope(st, scope)

			// Behind the reader, or past them and only being sized up: read the
			// answers back rather than drawing.
			if ahead || (index < limit && !s.stepNeedsRequests(st.form)) {
				answered := s.answeredScope(st.form, values, fieldPrefix(index), wired)
				mergeScope(scope, s.formOutputs(st.form, answered))
				return
			}

			elements, local := s.buildElements(ctx, st.form, values, fieldPrefix(index), wired, creds)
			// At or past the limit is the step being drawn. It overshoots when
			// the step asked for turned out to be disabled.
			if index >= limit {
				state.elements = elements
			}
			mergeScope(scope, s.formOutputs(st.form, local))
		})

	state.index, state.reached, state.skipped = trail.landed, trail.reached, trail.skipped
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

	s.walkBlocks(ctx, k, limit, creds, func(st klyftStep, index int, scope eval.Scope, ahead bool) {
		if ahead {
			return
		}
		elements, local := s.drawStep(ctx, st, index, values, scope, creds)

		if bad.Step < 0 {
			for i := range elements {
				if why := elementComplaint(&elements[i]); why != "" {
					bad = complaint{Step: index, Field: elements[i].Field, Why: why}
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

func mergeScope(into, from eval.Scope) { maps.Copy(into, from) }

// stepNeedsRequests reports whether reading a step back from what the browser
// posted would reach a different answer than drawing it.
//
// It would when anything that path evaluates reads a name the form's own
// request blocks produce: skipping the request leaves the name unset, so an
// element counts as hidden and the visitor's answer is dropped.
func (s *Server) stepNeedsRequests(form *config.Form) bool {
	if form == nil || len(form.Request) == 0 {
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
	if len(produced) == 0 {
		return false
	}

	for _, expr := range form.Output {
		if s.readsAny(expr, produced) {
			return true
		}
	}
	for i := range form.Element {
		e := &form.Element[i]
		if s.readsAny(e.Visible, produced) {
			return true
		}
		if e.Default.IsExpr() && s.readsAny(e.Default.Expr, produced) {
			return true
		}
	}
	return false
}

// readsAny reports whether an expression depends on one of the given names.
func (s *Server) readsAny(expr config.Expr, names map[string]bool) bool {
	if expr.IsZero() {
		return false
	}
	t, err := s.exprCache().Get(string(expr))
	if err != nil {
		// Unreadable here means unreadable everywhere, and guessing cheap would
		// drop a value silently.
		return true
	}
	for _, dep := range t.Deps() {
		if names[dep] {
			return true
		}
	}
	return false
}

// answeredScope reads a form's values back from what the browser posted,
// without drawing the form.
//
// It has to reach the same answer drawing would. A control the form hid is not
// part of what the klyft collected, but its old value is still posted back in a
// hidden input, so reading the values alone would send something the review
// says was never collected.
func (s *Server) answeredScope(
	form *config.Form, values formValues, prefix string, wired eval.Scope,
) eval.Scope {
	local := make(eval.Scope, len(wired)+len(form.Element))
	mergeScope(local, wired)

	for i := range form.Element {
		e := &form.Element[i]
		if !e.Type.CollectsValue() || e.Name == "" || !s.elementVisible(e, local) {
			continue
		}
		field := fieldName(prefix, e.Name)
		one := values.One(field)
		if !values.Has(field) && !e.Default.IsZero() {
			one = s.text(e.Default, local)
		}
		local[e.Name] = elementValue(e.Type, values.All(field), one)
	}
	return local
}

func (s *Server) drawStep(
	ctx context.Context,
	st klyftStep, index int, values formValues, scope eval.Scope, creds map[string]string,
) ([]web.ElementView, eval.Scope) {
	return s.buildElements(ctx, st.form, values, fieldPrefix(index), s.stepScope(st, scope), creds)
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
			out = append(out, web.HiddenValue{Field: name, Value: v})
		}
	}
	return out
}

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
	s.runs.FinishKlyft(runID, last)
}
