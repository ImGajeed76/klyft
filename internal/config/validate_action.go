package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ImGajeed76/klyft/internal/icons"
)

// Validation of buttons, which a view has in two shapes: a widget and a table
// column. Both name one destination; a column shares only the scope-free half,
// because its expressions read a row klyft has not fetched.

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

// checkAction validates a button's destination and wiring.
func (v *validator) checkAction(file, where, label string, a Action, scope *Scope) {
	if !v.checkActionShape(file, where, label, a) {
		return
	}

	if target, ok := v.cfg.Request[a.Request]; ok {
		v.checkDeclaredInputs(file, where, target.Input, a.Input, scope, target.File)
	}
	v.checkKlyftPrefill(file, where, a, scope)

	// No row here. A widget is not drawn per row, so a confirm reading one
	// renders empty, and an empty confirm is a button that asks nothing: the
	// config says a question is put to someone and none is. Only a column's
	// confirm may read a row, and that one is checked where columns are.
	if t := v.exprOf(file, where+" confirm", a.Confirm); t != nil {
		v.checkScope(file, where+" confirm", t, scope)
	}
}

// checkKlyftPrefill checks what a button opening a klyft hands it. A klyft
// declares no inputs, so these arrive as the first step's answers and the names
// have to be that form's controls.
func (v *validator) checkKlyftPrefill(file, where string, a Action, scope *Scope) {
	target, ok := v.cfg.Klyft[a.Klyft]
	if !ok || len(target.Step) == 0 {
		return
	}
	form, ok := v.cfg.Form[target.Step[0].Form]
	if !ok {
		return
	}

	controls := make(map[string]bool, len(form.Element))
	for i := range form.Element {
		if e := &form.Element[i]; e.Name != "" && e.Type.CollectsValue() {
			controls[e.Name] = true
		}
	}

	for _, name := range sortedMapKeys(a.Input) {
		if !controls[name] {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary: fmt.Sprintf("%s prefills %q, which is not a control on the first step of %q",
					where, name, a.Klyft),
				Detail: fmt.Sprintf("Opening a klyft fills in its first step, so these are the\n"+
					"element names in %s.", form.File),
				Hint: hintNearest(name, sortedMapKeys(controls)),
			})
			continue
		}
		if scope != nil {
			v.checkExprInScope(file, fmt.Sprintf("%s input %q", where, name), a.Input[name], scope)
		}
	}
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
	v.checkDestructiveHasConfirm(file, where, a)
	v.checkActionLook(file, where, label, a)
	return true
}

// checkDestructiveHasConfirm refuses an irreversible action with nothing asked
// before it.
//
// Caught at load rather than left to the author's judgment, because this is the
// one mistake in a config that cannot be undone by fixing the config. A button
// marked destructive is one klyft has been told will destroy something, and a
// row of them a mouse-width apart is a misclick away from the wrong guest.
func (v *validator) checkDestructiveHasConfirm(file, where string, a Action) {
	if !a.IsDestructive() || !a.Confirm.IsZero() {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  where + " is destructive but asks nothing first",
		Detail:   "A destructive action cannot be undone by editing the config afterwards.",
		Hint:     `Add a confirm, such as confirm = "Delete {{ name }}?"`,
	})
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
			Hint:     "Say what it does: label = \"Reboot\".",
		})
	}
	if a.Icon != "" && !icons.Has(a.Icon) {
		v.diags.Add(Diagnostic{
			Severity: SeverityWarning,
			File:     file,
			Summary:  fmt.Sprintf("%s uses icon %q, which does not exist", where, a.Icon),
			Detail:   fmt.Sprintf("klyft ships %d Lucide icons; unknown names fall back to a box.", icons.Count()),
			Hint:     hintNearest(a.Icon, icons.Names()),
		})
	}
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
		if _, ok := v.cfg.Request[a.Request]; !ok {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("%s uses request %q, which does not exist", where, a.Request),
				Hint:     hintNearest(a.Request, sortedRequestIDs(v.cfg)),
			})
		}
	}
	if a.Klyft != "" {
		if _, ok := v.cfg.Klyft[a.Klyft]; !ok {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("%s opens klyft %q, which does not exist", where, a.Klyft),
				Hint:     hintNearest(a.Klyft, sortedKlyftIDs(v.cfg)),
			})
		}
	}
}
