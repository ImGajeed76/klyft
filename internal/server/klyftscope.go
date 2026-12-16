package server

import (
	"context"
	"maps"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

// Display-only cells and sort keys can fall back to nil on failure.
// Decisions need the availability flag returned by resolveValue.
func (s *Server) evalIn(name string, v config.Value, scope eval.Scope) any {
	return s.resolveValue(name, v, bindings{values: scope}).value
}

// If visibility depends on a failed read, neither showing nor hiding the
// step establishes its outputs. Keep dependent choices for a retry.
func (s *Server) finishStepVisibility(state *klyftState, st klyftStep, failed map[string]bool) {
	if st.visibilityUnavailable {
		state.collectionFailed = true
		s.markStepUnavailable(st.form, failed)
	}
}

func (s *Server) markStepUnavailable(form *config.Form, failed map[string]bool) {
	if form == nil {
		return
	}
	if !form.Inline {
		for name := range form.Output {
			failed[name] = true
		}
		return
	}
	maps.Copy(failed, s.requestOutputs(form))
	for i := range form.Element {
		if e := &form.Element[i]; e.NamesAValue() {
			failed[e.Name] = true
		}
	}
	for _, ref := range form.Blocks {
		if ref.Kind == config.BlockCompute {
			failed[ref.Name] = true
		}
	}
}

func (s *Server) buildStep(
	ctx context.Context, st klyftStep, values formValues, prefix string,
	state *klyftState, exec *run.Executor, outer bindings,
) []web.ElementView {
	if st.form == nil {
		return nil
	}
	local := s.stepScope(st, outer)
	elements, collectionFailed := s.buildElements(ctx, st.form, values, prefix, local, exec)
	state.collectionFailed = state.collectionFailed || collectionFailed
	if st.visibilityUnavailable {
		for i := range elements {
			elements[i].AnswerUnavailable = true
		}
	}
	if !st.form.Inline {
		s.publishForm(st.form, local, outer)
	}
	s.finishStepVisibility(state, st, outer.failed)
	return elements
}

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

	produced := s.requestOutputs(form)
	if len(produced) == 0 {
		return false
	}
	return form.Inline || s.needsOutputs(form, produced)
}

func (s *Server) requestOutputs(form *config.Form) map[string]bool {
	produced := make(map[string]bool)
	for i := range form.Request {
		target := form.Request[i].Target
		if target == nil {
			target = s.conf().Request[form.Request[i].Use]
		}
		if target != nil {
			for name := range target.Output {
				produced[name] = true
			}
		}
	}
	return produced
}

func (s *Server) needsOutputs(form *config.Form, produced map[string]bool) bool {
	for _, ref := range form.Blocks {
		if ref.Kind == config.BlockCompute && s.readsAny(form.Compute[ref.Index][ref.Name].Expr, produced) {
			produced[ref.Name] = true
		}
	}
	for _, expr := range form.Output {
		if s.readsAny(expr, produced) {
			return true
		}
	}
	for i := range form.Element {
		e := &form.Element[i]
		if s.validationUnavailable(e, produced) {
			return true
		}
		if choices, label := s.optionReads(e, produced); choices || label {
			return true
		}
		for _, expr := range []config.Expr{e.Visible, e.Default.Expr, e.Disabled} {
			if s.readsAny(expr, produced) {
				return true
			}
		}
	}
	return false
}

// readsAny reports whether an expression depends on one of the given names.
func (s *Server) readsAny(expr config.Expr, names map[string]bool) bool {
	if len(names) == 0 || expr.IsZero() {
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

const inputPrefix = "_input_"

func (s *Server) klyftInputs(k *config.Klyft, values formValues) (eval.Scope, string) {
	scope := s.conf().Global.LocalScope(k.Constants)
	for _, name := range k.InputOrder {
		decl := k.Input[name]
		if values.Has(inputPrefix + name) {
			scope[name] = values.One(inputPrefix + name)
		} else {
			scope[name] = s.resolveStepInput(name, decl, "", bindings{}, bindings{values: scope}).value
		}
		if decl.Required && (scope[name] == nil || scope[name] == "") {
			return scope, name
		}
	}
	return scope, ""
}
