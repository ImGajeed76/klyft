package config

import (
	"fmt"
	"strings"

	"github.com/ImGajeed76/klyft/internal/eval"
)

// exprOf compiles a Value that may hold an expression, reporting a located
// error. Returns nil for a literal or an omitted value.
func (v *validator) exprOf(file, where string, val Value) *eval.Template {
	if !val.IsExpr() {
		return nil
	}
	return v.expr(file, where, val.Expr)
}

// exprOnly compiles an expression for syntax without checking its names.
//
// Used inside table columns, where expressions read fields of a row that klyft
// cannot know without running the request. A syntax error is still a syntax
// error; an unknown name is not knowable here.
func (v *validator) exprOnly(file, where string, e Expr) {
	v.expr(file, where, e)
}

// checkExprInScope compiles an expression and checks every name it reads.
func (v *validator) checkExprInScope(file, where string, e Expr, scope *Scope, builtins ...string) {
	t := v.expr(file, where, e)
	v.checkScope(file, where, t, scope, builtins...)
}

// checkValueMap checks a table of config values, such as a request body.
func (v *validator) checkValueMap(file, where string, m map[string]Value, scope *Scope, builtins ...string) {
	for _, key := range sortedMapKeys(m) {
		if t := v.exprOf(file, fmt.Sprintf("%s %q", where, key), m[key]); t != nil {
			v.checkScope(file, fmt.Sprintf("%s %q", where, key), t, scope, builtins...)
		}
	}
}

// checkUseRef validates a call site: that it names something real, and that it
// supplies what that thing declared it needs.
func (v *validator) checkUseRef(file, where string, ref *UseRef, scope *Scope) {
	v.checkExprInScope(file, where+" disabled", ref.Disabled, scope)

	target, ok := v.cfg.Request[ref.Use]
	switch {
	case ref.Use == "":
		v.diags.Errorf(file, 0, "%s names no request", where)
		return
	case !ok:
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s uses request %q, which does not exist", where, ref.Use),
			Hint:     hintNearest(ref.Use, sortedRequestIDs(v.cfg)),
		})
		return
	}

	v.checkUseInputs(file, where, target, ref.Input, scope)

	// The request's outputs become names the caller can read below this point.
	for _, name := range sortedMapKeys(target.Output) {
		scope.Declare(name, fromRequest+" "+ref.Use)
	}
}

// checkUseInputs checks the wiring at one call site.
func (v *validator) checkUseInputs(
	file, where string, target *Request, wiring map[string]Expr, scope *Scope, builtins ...string,
) {
	if target == nil {
		return
	}
	v.checkDeclaredInputs(file, where, target.Input, wiring, scope, target.File, builtins...)
}

// checkDeclaredInputs is the heart of load-time wiring validation.
//
// It reports three distinct mistakes, which are worth distinguishing because
// they have different fixes: supplying something the callee never declared,
// omitting something it requires, and wiring from a name that is not in scope.
func (v *validator) checkDeclaredInputs(
	file, where string,
	declared map[string]InputDecl,
	wiring map[string]Expr,
	scope *Scope,
	targetFile string,
	builtins ...string,
) {
	for _, name := range sortedMapKeys(wiring) {
		if _, ok := declared[name]; !ok {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("%s supplies %q, which is not one of its inputs", where, name),
				Detail:   declaredInputsDetail(declared, targetFile),
				Hint:     hintNearest(name, sortedMapKeys(declared)),
			})
			continue
		}
		v.checkExprInScope(file, fmt.Sprintf("%s input %q", where, name), wiring[name], scope, builtins...)
	}

	for _, name := range sortedMapKeys(declared) {
		decl := declared[name]
		if !decl.Required {
			continue
		}
		if _, supplied := wiring[name]; supplied {
			continue
		}
		// A default, a fixed value, or an environment variable all satisfy a
		// requirement without the caller saying anything.
		if !decl.Default.IsZero() || !decl.Value.IsZero() || decl.Env != "" {
			continue
		}

		d := Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s does not supply required input %q", where, name),
			Detail:   declaredInputsDetail(declared, targetFile),
		}
		// The most common cause is that the name is right there in scope and
		// the author simply forgot to wire it, so say so.
		if scope.Has(name) {
			d.Hint = fmt.Sprintf("%q is in scope here. Wire it with: %s = \"{{ %s }}\"", name, name, name)
		}
		v.diags.Add(d)
	}
}

// declaredInputsDetail lists what the callee actually takes.
func declaredInputsDetail(declared map[string]InputDecl, targetFile string) string {
	if len(declared) == 0 {
		return targetFile + " declares no inputs."
	}

	names := sortedMapKeys(declared)
	parts := make([]string, 0, len(names))
	for _, n := range names {
		if declared[n].Required {
			parts = append(parts, n+" (required)")
			continue
		}
		parts = append(parts, n)
	}
	return targetFile + " takes:  " + strings.Join(parts, "  ")
}

// checkWidgetLayout reports widgets that would fight over the same cells.
//
// Two widgets may share cells only when their visibility conditions can be
// proven mutually exclusive. The proof is deliberately limited to comparisons
// against literals, which is enough for the real case (one variable selecting
// which of several widgets to show) and keeps the check decidable. When it
// cannot prove exclusivity it says so rather than guessing, because an unproven
// overlap and a definite one need different words.
func (v *validator) checkWidgetLayout(view *View) {
	for i := range view.Widget {
		for j := i + 1; j < len(view.Widget); j++ {
			a, b := &view.Widget[i], &view.Widget[j]
			if !a.Rect().Overlaps(b.Rect()) {
				continue
			}
			v.reportOverlap(view, a, b)
		}
	}
}

func (v *validator) reportOverlap(view *View, a, b *Widget) {
	cells := a.Rect().Normalized().String() + " and " + b.Rect().Normalized().String()

	if a.Visible.IsZero() && b.Visible.IsZero() {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     view.File,
			Summary:  "two widgets occupy the same cells",
			Detail:   cells + " overlap, and neither has a visible condition,\nso both would always render on top of each other.",
			Hint:     "Move one, or give them visible conditions that cannot both be true.",
		})
		return
	}

	exclusive, provable := provablyExclusive(a.Visible, b.Visible)
	if provable && exclusive {
		return
	}

	d := Diagnostic{
		Severity: SeverityError,
		File:     view.File,
		Summary:  "two widgets may be visible in the same cells",
		Detail:   cells + " overlap.",
		Hint:     "Move one, or make their visible conditions provably exclusive.",
	}
	if !provable {
		d.Detail += "\nklyft cannot prove their visible conditions are mutually exclusive.\n" +
			"It can only reason about comparisons against fixed values."
	}
	v.diags.Add(d)
}

// provablyExclusive decides whether two visibility conditions can both be true.
//
// It returns (exclusive, provable). Unprovable is not the same as wrong, and the
// caller says so differently.
//
// The reasoning is deliberately small: each condition is reduced to the set of
// literal values it requires a variable to equal. If both pin the same variable
// to different values, they cannot both hold. Anything more complex is reported
// as unprovable rather than guessed at.
func provablyExclusive(a, b Expr) (exclusive, provable bool) {
	if a.IsZero() || b.IsZero() {
		// One always renders, so the other must not overlap it.
		return false, true
	}

	aEq, aOK := equalityConstraints(string(a))
	bEq, bOK := equalityConstraints(string(b))
	if !aOK || !bOK {
		return false, false
	}

	for name, aVal := range aEq {
		if bVal, both := bEq[name]; both && aVal != bVal {
			return true, true
		}
	}
	return false, true
}

// equalityConstraints extracts `name == "literal"` pairs from a condition.
//
// Only conditions built from equality tests joined by && are understood, which
// is the shape the real case takes. Anything else returns false, and the caller
// reports that it could not prove the result rather than assuming one.
func equalityConstraints(src string) (map[string]string, bool) {
	body := strings.TrimSpace(src)
	body = strings.TrimPrefix(body, "{{")
	body = strings.TrimSuffix(body, "}}")

	out := make(map[string]string)
	for _, clause := range strings.Split(body, "&&") {
		name, value, ok := strings.Cut(clause, "==")
		if !ok {
			return nil, false
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)

		if name == "" || !isPlainIdentifier(name) {
			return nil, false
		}
		literal, ok := unquote(value)
		if !ok {
			return nil, false
		}
		out[name] = literal
	}
	return out, len(out) > 0
}

// isPlainIdentifier reports whether s is a bare name, with no calls, indexing,
// or member access that would make its value unpredictable here.
func isPlainIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// unquote reads a quoted string or a bare number as a literal value.
func unquote(s string) (string, bool) {
	if len(s) >= 2 {
		if (s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"') {
			return s[1 : len(s)-1], true
		}
	}
	if s == "true" || s == "false" {
		return s, true
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	if s == "" {
		return "", false
	}
	return s, true
}
