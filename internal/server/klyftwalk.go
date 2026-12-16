package server

import (
	"context"
	"strconv"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/web"
)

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

// A walk draws the first visible step at or after limit. Back across a
// hidden step keeps the preceding visible controls instead.
type walkTarget struct {
	limit           int
	validateThrough int
	back            bool
	submitting      bool
}

// Only a step preceding a redraw or Back can skip display-only reads.
// Review and validation always need the complete controls.
func (t walkTarget) answersOnly(index, steps int) bool {
	return t.limit < steps && index < t.limit && index > t.validateThrough
}

// A submit without review can only leave the step that displayed Run.
// If a pending edit reveals more steps, draw the first as Next would.
func submitTarget(k *config.Klyft, from int) walkTarget {
	if !k.ShowsReview() && from >= 0 && from < len(k.Step) {
		return walkTarget{limit: from + 1, validateThrough: from, submitting: true}
	}
	return walkTarget{limit: len(k.Step), validateThrough: len(k.Step), submitting: true}
}

func (st klyftState) landingStep(k *config.Klyft) int {
	if st.index >= 0 {
		return st.index
	}
	// Every remaining step is hidden. Fall back to review or the last
	// visible step when review is disabled.
	if k.ShowsReview() {
		return len(k.Step)
	}
	step, ok := st.before(len(k.Step))
	if !ok && len(k.Step) > 0 {
		// The empty form can offer Run, but is distinct from step zero.
		return -1
	}
	return step
}

// klyftStep is one page of the flow, either a form or the generated review.
type klyftStep struct {
	title  string
	form   *config.Form
	review bool
	direct bool

	// visible is read against the klyft's scope at that point, so it can depend
	// on what earlier steps handed back.
	visible               config.Expr
	visibilityUnavailable bool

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
		form := k.Step[i].Inline
		if form == nil {
			form = s.conf().Form[k.Step[i].Form]
		}
		out = append(out, klyftStep{
			title:   stepTitle(&k.Step[i], i),
			direct:  !k.ShowsReview(),
			form:    form,
			wiring:  k.Step[i].Input,
			visible: k.Step[i].Visible,
		})
	}
	if k.ShowsReview() {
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
	bad                 complaint
	review              []web.ReviewItem
	confirm             string
	submitChanged       bool
	collectionFailed    bool
	decisionUnavailable bool
	unavailableRows     map[string]bool
	confirmProse        eval.Prose
	firstLoadFailure    int
	// scope is what the klyft has collected: every step's outputs, and every
	// request block the walk reached.
	scope eval.Scope
	// elements are the controls of the step the walk stopped at.
	elements []web.ElementView
	// index is the first failed step or the visible step we landed on.
	// It stays -1 if the walk reached the end of collection.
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

// A single pass supplies validation, review and submission. Re-fetching an
// option list after validation could submit a different object than we checked.
func (s *Server) walkKlyft(ctx context.Context, k *config.Klyft, values formValues, target walkTarget, creds map[string]string) klyftState {
	steps := s.klyftSteps(k)
	scope, _ := s.klyftInputs(k, values)
	state := klyftState{bad: noComplaint, index: -1, scope: scope, firstLoadFailure: -1}
	outer := bindings{values: scope, failed: make(map[string]bool)}
	exec := s.executorFor(creds)
	lastRequired := lastUnconditionalStep(steps)
	var completePrevious func() []web.ElementView

	for pos, ref := range k.Blocks {
		i := ref.Index
		switch ref.Kind {
		case config.BlockCompute:
			s.compute(outer, ref, k.Compute)
		case config.BlockRequest:
			if state.needsCollection(lastRequired) {
				s.runFormRequest(ctx, exec, &k.Request[i], outer)
			}
		case config.BlockStep:
			st := steps[i]
			st.visibilityUnavailable = s.readsAny(st.visible, outer.failed)
			if !s.shown(st.visible, outer.values, "step visible", st.title) {
				s.finishStepVisibility(&state, st, outer.failed)
				state.skipStep(i, target, completePrevious)
				continue
			}
			state.reached = append(state.reached, i)

			if state.index >= 0 {
				s.previewSteps(ctx, k, steps, pos, values, &state, outer)
				return state
			}
			fetch := exec
			completePrevious = nil
			if target.answersOnly(i, len(k.Step)) && !s.stepNeedsRequests(st.form) {
				fetch = nil
				// A request used only for display (for example, help text) can
				// wait until Back actually lands here. Keep this step's inputs
				// so completing it never repeats earlier reads.
				if target.back && st.form != nil && len(st.form.Request) != 0 {
					previous := outer.clone()
					completePrevious = func() []web.ElementView {
						return s.buildStep(ctx, st, values, fieldPrefix(i), &klyftState{}, exec, previous)
					}
				}
			}
			elements := s.buildStep(ctx, st, values, fieldPrefix(i), &state, fetch, outer)
			if !state.completedStep(elements, i, target, st, values) {
				continue
			}
			// A hidden final step may take us straight to review. Keep the
			// completed rows from this pass rather than repeating its reads.
			if generatedReview(k) {
				state.addReview(st.title, elements, len(k.Step))
			}
		}
	}
	s.checkSubmission(k, target, &state, outer.failed)
	return state
}

// Once another visible step follows the landing step, this page cannot
// submit. Only the step list still needs later answers. Keep those in a
// scratch scope so skipped reads cannot invalidate the current form.
func (s *Server) previewSteps(ctx context.Context, k *config.Klyft, steps []klyftStep, first int, values formValues, state *klyftState, outer bindings) {
	// The first visible step was already counted. Only build answers
	// through the last condition that could read them.
	end := len(k.Blocks) - 1
	for end > first {
		ref := k.Blocks[end]
		if ref.Kind == config.BlockStep && !steps[ref.Index].visible.IsZero() {
			break
		}
		end--
	}
	local := outer.clone()
	for pos, ref := range k.Blocks[first:] {
		switch ref.Kind {
		case config.BlockCompute:
			if first+pos < end {
				s.compute(local, ref, k.Compute)
			}
		case config.BlockStep:
			i := ref.Index
			step := steps[i]
			if pos > 0 {
				if !s.shown(step.visible, local.values, "step visible", step.title) {
					state.skipped = append(state.skipped, i)
					continue
				}
				state.reached = append(state.reached, i)
			}
			if first+pos < end {
				s.buildStep(ctx, step, values, fieldPrefix(i), &klyftState{}, nil, local)
			}
		}
	}
}

func (s *Server) checkSubmission(k *config.Klyft, target walkTarget, state *klyftState, failed map[string]bool) {
	state.unavailableRows = s.unavailableReviewRows(k, failed)
	// A generated review depends on the collected form as a whole.
	// An outage can also hide a row or step, leaving no row to mark.
	generatedUnavailable := generatedReview(k) && state.collectionFailed
	state.decisionUnavailable = generatedUnavailable || s.readsAny(k.Button.Confirm.Expr, failed) || len(state.unavailableRows) > 0
	if state.decisionUnavailable {
		state.collectionFailed = true
		return
	}
	if target.submitting && !state.collectionFailed && s.submissionUnavailable(k, failed) {
		state.collectionFailed = true
	}
	state.confirm, state.confirmProse = s.confirmText(config.Action{Confirm: k.Button.Confirm}, state.scope)
}

func (s *Server) unavailableReviewRows(k *config.Klyft, failed map[string]bool) map[string]bool {
	rows, custom := k.Review.(map[string]any)
	if !custom || len(failed) == 0 {
		return nil
	}
	missing := make(map[string]bool)
	for _, name := range k.ReviewOrder {
		if src, ok := rows[name].(string); ok && s.readsAny(config.Expr(src), failed) {
			missing[name] = true
		}
	}
	return missing
}

func (st *klyftState) skipStep(index int, target walkTarget, completePrevious func() []web.ElementView) {
	st.skipped = append(st.skipped, index)
	if !target.back || index != target.limit {
		return
	}
	if previous, ok := st.before(index); ok {
		st.index = previous
		if completePrevious != nil {
			st.elements = completePrevious()
		}
	}
}

// Keep the last visible controls even on submit. A changed confirmation
// may need to return to them without fetching the answers a second time.
func (st *klyftState) completedStep(elements []web.ElementView, index int, target walkTarget, step klyftStep, values formValues) bool {
	st.elements = elements
	// Keep actionable field feedback, even if a missing default also
	// prevents a direct submission. The operator can still pick a value.
	if index <= target.validateThrough {
		st.bad = stepComplaint(elements, index)
	}
	// Without a review page this step is the only place where the
	// user can see the name of the target before committing.
	if step.direct && missingDecision(elements) {
		st.collectionFailed = true
		if target.submitting {
			st.index = index
			return false
		}
	}
	// Draw a changed step from this same pass, including its current
	// choices, before accepting even a valid default.
	if st.bad.Step >= 0 || index >= target.limit || target.submitting && step.displayChanged(index, elements, values) {
		st.index = index
		return false
	}
	rememberSelections(values, elements)
	for i := range elements {
		if elements[i].ChoicesUnavailable && st.firstLoadFailure < 0 {
			st.firstLoadFailure = index
		}
	}
	return true
}

// A review is always reachable. Without one, an earlier step can become
// the final step if every step after it is conditional.
func lastUnconditionalStep(steps []klyftStep) int {
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].visible.IsZero() {
			return i
		}
	}
	return -1
}

func (st klyftState) needsCollection(lastRequired int) bool {
	if st.bad.Step >= 0 {
		return false
	}
	if st.index < 0 {
		return true
	}
	// The final button reads the complete collection scope, including
	// requests between conditional steps or after hidden ones.
	return st.index >= lastRequired && st.reached[len(st.reached)-1] == st.index
}

func stepComplaint(elements []web.ElementView, index int) complaint {
	for i := range elements {
		if why := elementComplaint(&elements[i]); why != "" {
			return complaint{Step: index, Field: elements[i].Field, Why: why}
		}
	}
	return noComplaint
}
