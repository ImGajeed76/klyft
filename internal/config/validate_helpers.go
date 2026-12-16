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

// checkExprInScope compiles an expression and checks every name it reads.
func (v *validator) checkExprInScope(file, where string, e Expr, scope *Scope, builtins ...string) {
	t := v.expr(file, where, e)
	v.checkScope(file, where, t, scope, builtins...)
}

// checkUseRef validates a call site: that it names something real, and that it
// supplies what that thing declared it needs.
func (v *validator) checkUseRef(file, where string, ref *UseRef, scope *Scope) {
	v.checkExprInScope(file, where+" disabled", ref.Disabled, scope)

	target, ok := v.cfg.Request[ref.Use]
	switch {
	case ref.Target != nil:
		target = ref.Target
		v.checkExchange(target, scope.Clone())
	case ref.Use == "":
		v.diags.Errorf(file, 0, "%s names no request", where)
		return
	case !ok:
		if v.failedUnit(DirRequests, ref.Use) {
			return
		}
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s uses request %q, which does not exist", where, ref.Use),
			Hint:     hintNearest(ref.Use, sortedRequestIDs(v.cfg)),
		})
		return
	}

	v.checkUseInputs(file, where, target, ref.Input, scope)

	private := make(map[string]bool)
	for _, label := range ref.OnceOrder {
		name := ref.Once[label]
		if _, ok := target.Output[name]; !ok {
			v.diags.Errorf(file, 0, "%s once %q names unknown output %q", where, label, name)
		} else if private[name] || scope.Has(name) {
			v.diags.Errorf(file, 0, "%s once output %q is already used", where, name)
		}
		private[name] = true
	}
	// Only public outputs enter the scope of later steps.
	for _, name := range sortedMapKeys(target.Output) {
		if private[name] {
			continue
		}
		v.declare(file, scope, name, fromRequest+" "+ref.Use)
	}
}

// checkUseInputs checks the wiring at one call site.
func (v *validator) checkUseInputs(
	file, where string, target *Request, wiring map[string]Expr, scope *Scope, builtins ...string,
) {
	if target == nil {
		return
	}
	v.checkDeclaredInputs(file, where, target.Input, wiring, scope, target.File, directInputs, builtins...)
}

type inputTransport int

const (
	directInputs inputTransport = iota
	queryInputs
)

// Button URLs omit empty pairs so the destination can apply its defaults.
// Leave computed values to runtime and syntax errors to the expression check.
func emptyQueryValue(wire Expr, t *eval.Template) bool {
	if t == nil {
		return wire == ""
	}
	return t.IsEmptyLiteral()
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
	transport inputTransport,
	builtins ...string,
) {
	v.checkWiredNames(file, where, declared, wiring, targetFile)

	for _, name := range sortedMapKeys(declared) {
		if wire, supplied := wiring[name]; supplied {
			label := fmt.Sprintf("%s input %q", where, name)
			t := v.expr(file, label, wire)
			v.checkScope(file, label, t, scope, builtins...)
			if transport == directInputs || !emptyQueryValue(wire, t) {
				continue
			}
		}
		decl := declared[name]
		if !decl.Required || decl.AnswersItself() {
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

// checkIcon warns rather than errors: an unknown icon still renders a fallback,
// but silently drawing a box for "servers" instead of "server" is the kind of
// thing nobody thinks to look for.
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
