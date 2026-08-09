package server

import (
	"context"
	"maps"
	"os"
	"slices"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/web"
)

// What a klyft step reads and what it hands back: resolving a form's inputs,
// reading its answers back from the browser, and its [output] block.

// secretValues collects what a visitor typed into every `secret` element of a
// klyft, so the executor can keep those values out of what it records.
//
// Read from the posted values rather than from the scope, because the scope has
// already been through a form's outputs and may carry the value under a name
// the config chose. This is the one place all of it is still spelled the way
// the browser sent it.
func (s *Server) secretValues(k *config.Klyft, values formValues) []string {
	var out []string
	for i := range k.Step {
		form, ok := s.conf().Form[k.Step[i].Form]
		if !ok {
			continue
		}
		prefix := fieldPrefix(i)
		for j := range form.Element {
			e := &form.Element[j]
			if e.Type != config.ElementSecret || e.Name == "" {
				continue
			}
			if v := values.One(fieldName(prefix, e.Name)); v != "" {
				out = append(out, v)
			}
		}
	}
	return out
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
	// One pass in name order, so a default reads only the siblings settled
	// before it. Settling the step's wiring first would let a default read a
	// sibling that sorts after it, and only when the caller happened to wire
	// that one, so the same form would answer differently per klyft.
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
		// The default first, then the complaint, the same order the request path
		// resolves them in: load counts a declared default as satisfying
		// `required`, so warning ahead of it is noise about a sound file.
		if !decl.Default.IsZero() {
			return s.evalIn(name, decl.Default, own)
		}
		if decl.Required {
			// A request refuses to run on this; a form has nowhere to refuse to,
			// so it says so and draws the control empty.
			s.log.Warn("step input", "input", name,
				"error", "required, and "+decl.Env+" is not set")
		}
		// Empty rather than unset, so a form and a request answer an unset
		// variable the same way and `{{ x == '' }}` means the same in both.
		return ""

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
		if !e.NamesAValue() || !s.elementVisible(e, local) {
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
