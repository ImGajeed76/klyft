package config

import (
	"fmt"
	"strings"

	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/icons"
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
			continue // Already reported by checkWiredNames.
		}
		v.checkExprInScope(file, fmt.Sprintf("%s input %q", where, name), wiring[name], scope, builtins...)
	}
	v.checkWiredNames(file, where, declared, wiring, targetFile)

	for _, name := range sortedMapKeys(declared) {
		decl := declared[name]
		if !decl.Required {
			continue
		}
		if _, supplied := wiring[name]; supplied {
			continue
		}
		if decl.AnswersItself() {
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

// checkWiredNames refuses a call site supplying a name the target never
// declared.
//
// Separate from the expressions, which need a scope. A table column has none:
// its values read a row klyft cannot know without running the request. The
// names are still knowable, so they are still checked.
func (v *validator) checkWiredNames(
	file, where string, declared map[string]InputDecl, wiring map[string]Expr, targetFile string,
) {
	for _, name := range sortedMapKeys(wiring) {
		if _, ok := declared[name]; ok {
			continue
		}
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s supplies %q, which is not one of its inputs", where, name),
			Detail:   declaredInputsDetail(declared, targetFile),
			Hint:     hintNearest(name, sortedMapKeys(declared)),
		})
	}
}

// checkIcon warns about a name klyft does not have.
//
// A warning, not an error: an unknown icon still renders a fallback and the
// thing works. But silently drawing a box when someone wrote "servers" instead
// of "server" is the kind of thing nobody thinks to look for.
func (v *validator) checkIcon(file, where, name string) {
	if name == "" || icons.Has(name) {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityWarning,
		File:     file,
		Summary:  fmt.Sprintf("%s uses icon %q, which does not exist", where, name),
		Detail:   fmt.Sprintf("klyft ships %d Lucide icons; unknown names fall back to a box.", icons.Count()),
		Hint:     hintNearest(name, icons.Names()),
	})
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
