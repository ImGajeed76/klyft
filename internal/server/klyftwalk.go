package server

import (
	"context"
	"strconv"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/web"
)

// Walking a klyft: which steps exist, which of them is drawn, and how the walk
// reaches it. See klyft.go for the handlers that call this.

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
