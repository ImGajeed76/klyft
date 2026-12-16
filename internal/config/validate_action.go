package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ImGajeed76/klyft/internal/eval"
)

// notAButton reports wiring that is checked and then never drawn.
func notAButton(file, where string) Diagnostic {
	return Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  where + " names a request or a klyft but is not a button",
		Detail:   "Only a button fires one. Anything else renders as text.",
		Hint:     "Set type = \"button\", or drop the request and klyft keys.",
	}
}

func (v *validator) checkDisabled(file, where string, kind WidgetType, disabled Expr, scope *Scope) {
	if disabled.IsZero() {
		return
	}
	switch kind {
	case WidgetButton:
		v.checkExprInScope(file, where+" disabled", disabled, scope)
	case WidgetActions:
		v.diags.Errorf(file, 0, "%s cannot disable an action group, put disabled on each action", where)
	default:
		v.refuseUnusedField(file, where, "disabled", "button")
	}
}

// checkAction validates a button's destination and wiring.
func (v *validator) checkAction(file, where, label string, a Action, scope *Scope) {
	if !v.checkActionShape(file, where, label, a) {
		return
	}

	if target, ok := v.cfg.Request[a.Request]; ok {
		v.checkDeclaredInputs(file, where, target.Input, a.Input, scope, target.File, queryInputs)
	}
	if target := v.cfg.Klyft[a.Klyft]; target != nil {
		v.checkDeclaredInputs(file, where, target.Input, a.Input, scope, target.File, queryInputs)
	}
	if a.Target != nil {
		actionValidator := *v
		actionValidator.capture = make(map[string][]string)
		actionValidator.checkExchange(a.Target, scope.Clone())
		a.Target.Captures = actionValidator.capture
	}

	if t := v.exprOf(file, where+" confirm", a.Confirm); t != nil {
		v.checkScope(file, where+" confirm", t, scope)
	}
}

// A whole read anywhere in the exchange wins over individual field reads,
// even if a later expression only needs one field.
func (v *validator) captureRead(name string, t *eval.Template) {
	fields, seen := v.capture[name]
	if t.ReadsWhole(name) || (seen && fields == nil) {
		v.capture[name] = nil
		return
	}
	for _, key := range t.MemberNames(name) {
		if !slices.Contains(fields, key) {
			fields = append(fields, key)
		}
	}
	v.capture[name] = fields
}

// checkActionShape validates a button's destination and how it is drawn, and
// reports whether it names one at all. Independent of scope throughout, which is
// what lets a column share it.
func (v *validator) checkActionShape(file, where, label string, a Action) bool {
	if !a.IsSet() {
		v.diags.Errorf(file, 0, "%s is a button but names neither a request nor a klyft", where)
		return false
	}
	v.checkActionTargets(file, where, a)
	v.checkActionLook(file, where, label, a)
	return true
}

// checkActionLook validates how a button is drawn.
//
// An unknown style would render as an unstyled button, which looks like a
// styling bug rather than a typo. An unknown icon is a warning rather than an
// error, matching sidebar entries: the button still works, it just draws a
// fallback nobody asked for.
func (v *validator) checkActionLook(file, where, label string, a Action) {
	if a.Style != "" && !slices.Contains(ButtonStyles, a.Style) {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s has unknown style %q", where, a.Style),
			Detail:   "Known styles: " + strings.Join(ButtonStyles, ", "),
			Hint:     hintNearest(a.Style, ButtonStyles),
		})
	}
	// An icon is not a name. A button whose only content is a decorative glyph
	// is announced as "button" and nothing else, and klyft cannot invent the
	// word because it does not know what the request does.
	if label == "" {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  where + " has no label",
			Detail:   "A button's label is its text and its accessible name.",
			Hint:     "Say what it does: label = \"Roll back\".",
		})
	}
	v.checkIcon(file, where, a.Icon)
}

// checkActionTargets makes sure a button points at exactly one real thing.
func (v *validator) checkActionTargets(file, where string, a Action) {
	if a.Request != "" && a.Klyft != "" {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  where + " names both a request and a klyft",
			Detail:   "A button does one or the other.",
		})
		return
	}

	if a.Request != "" {
		if _, ok := v.cfg.Request[a.Request]; !ok && !v.failedUnit(DirRequests, a.Request) {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("%s uses request %q, which does not exist", where, a.Request),
				Hint:     hintNearest(a.Request, sortedRequestIDs(v.cfg)),
			})
		}
	}
	if a.Klyft != "" {
		if _, ok := v.cfg.Klyft[a.Klyft]; !ok && !v.failedUnit(DirKlyfts, a.Klyft) {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("%s opens klyft %q, which does not exist", where, a.Klyft),
				Hint:     hintNearest(a.Klyft, sortedKlyftIDs(v.cfg)),
			})
		}
	}
}
