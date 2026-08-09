package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ImGajeed76/klyft/internal/eval"
)

// fieldLabel names the field in a diagnostic. Not ElementLabel, which is an
// element's type and happens to spell the same word.
const fieldLabel = "label"

// checkPlainText rejects an expression written into a field that never
// evaluates one.
//
// Without this klyft prints the braces. Someone writes help = "{{ name }}",
// sees {{ name }} on the page, and has nothing to tell them whether the
// expression is wrong or the field simply does not take one. Saying so at load
// is the difference between a typo and a mystery.
func (v *validator) checkPlainText(file, where string, fields map[string]string) {
	for _, name := range sortedMapKeys(fields) {
		if !strings.Contains(fields[name], exprOpen) {
			continue
		}
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s %s contains an expression, which it cannot evaluate", where, name),
			Detail:   "Refused rather than printed with its braces showing.",
			Hint:     "Use help for text that reads state, or write it out in full here.",
		})
	}
}

// checkKlyft validates a klyft: steps and requests interleaved, then submit.
func (v *validator) checkKlyft(k *Klyft) {
	file := k.File
	scope := NewScope()

	for _, ref := range k.Blocks {
		switch ref.Kind {
		case BlockRequest:
			if ref.Index < len(k.Request) {
				v.checkKlyftRequest(k, &k.Request[ref.Index], scope)
			}
		case BlockStep:
			if ref.Index < len(k.Step) {
				v.checkStep(file, &k.Step[ref.Index], scope)
			}
		}
	}

	if len(k.Step) == 0 && len(k.Submit) == 0 {
		v.diags.Errorf(file, 0, "klyft has neither steps nor submit, so it does nothing")
	}

	// The title renders before the submits, so it is checked against what the
	// steps collected and nothing more. A title reading a submit's output would
	// be empty at the moment the run panel needs a label.
	collected := scope.Clone()

	// Submit runs after every step, so it sees the final scope.
	for i := range k.Submit {
		v.checkUseRef(file, fmt.Sprintf("submit %d", i+1), &k.Submit[i], scope)
	}

	v.checkKlyftMeta(k, collected, scope)
}

// checkKlyftMeta validates the block the result screen is drawn from.
//
// Two scopes, because the two halves render at different moments: the title
// while the submits are still running, the rest once they are done and their
// outputs exist.
func (v *validator) checkKlyftMeta(k *Klyft, collected, final *Scope) {
	for _, name := range k.MetaOrder {
		expr, ok := k.Meta[name]
		if !ok {
			continue
		}
		where := fmt.Sprintf("meta %q", name)

		t := v.exprOf(k.File, where, Value{Expr: expr})
		if t == nil {
			continue
		}
		if readsCredential(t) {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     k.File,
				Summary:  where + " reads a credential",
				Detail: "The result screen is sent in the run JSON and kept in the browser's\n" +
					"storage. A credential named here would outlive the run.",
				Hint: "Describe what the klyft produced, not what it authenticated with.",
			})
			continue
		}

		if name == MetaTitle {
			v.checkScope(k.File, where, t, collected)
			continue
		}
		v.checkScope(k.File, where, t, final)
	}
}

// checkKlyftRequest validates a request block between a klyft's steps.
func (v *validator) checkKlyftRequest(k *Klyft, ref *UseRef, scope *Scope) {
	v.checkUseRef(k.File, "request", ref, scope)

	v.checkRedrawnRequestIsRead(k.File, "a klyft never runs between its steps", ref)
}

// checkRedrawnRequestIsRead refuses a write in a chain that runs while a page is
// being drawn: a form redraws on every keystroke, and a klyft's steps with it.
func (v *validator) checkRedrawnRequestIsRead(file, where string, ref *UseRef) {
	target, ok := v.cfg.Request[ref.Use]
	if !ok || target.IsSafe() {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary: fmt.Sprintf("request %q is a %s, which %s",
			ref.Use, target.MethodOrDefault(), where),
		Detail: "It redraws as someone types, so only reads happen there.\n" +
			"This block would be skipped every time, and anything it declares\nwould stay unset.",
		Hint: "Move it to [[submit]], which is where a klyft writes.",
	})
}

// checkStep validates one step and declares what its form exports.
func (v *validator) checkStep(file string, s *Step, scope *Scope) {
	where := fmt.Sprintf("step %q", s.Title)
	if s.Title == "" {
		where = "step"
	}

	form, ok := v.cfg.Form[s.Form]
	switch {
	case s.Form == "":
		v.diags.Errorf(file, 0, "%s names no form", where)
		return
	case !ok:
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s uses form %q, which does not exist", where, s.Form),
			Hint:     hintNearest(s.Form, sortedFormIDs(v.cfg)),
		})
		return
	}

	v.checkExprInScope(file, where+" disabled", s.Disabled, scope)
	v.checkDeclaredInputs(file, where, form.Input, s.Input, scope, form.File)
	v.checkStepWiresEverything(file, where, form, s)

	for _, name := range sortedMapKeys(form.Output) {
		scope.Declare(name, fromStep+" "+s.Form)
	}
}

// checkView validates a view: requests and widgets interleaved.
func (v *validator) checkView(view *View) {
	if d := view.Refresh.Duration(); d > 0 && d < MinRefresh {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     view.File,
			Summary:  fmt.Sprintf("refresh is %s, shorter than klyft will draw", view.Refresh),
			Detail: fmt.Sprintf("A refresh re-runs this view's whole request chain, from every\n"+
				"open tab. The shortest klyft honours is %s.", MinRefresh),
		})
	}

	scope := NewScope()
	for _, ref := range view.Blocks {
		switch ref.Kind {
		case BlockRequest:
			if ref.Index < len(view.Request) {
				v.checkViewRequest(view, &view.Request[ref.Index], scope)
			}
		case BlockWidget:
			if ref.Index < len(view.Widget) {
				v.checkWidget(view, &view.Widget[ref.Index], scope)
			}
		}
	}
}

// checkViewRequest validates a request that runs automatically on view load.
//
// Nothing is forbidden here: the config author is trusted, and a GET can leak
// as thoroughly as a DELETE destroys. But a mutating request wired to fire on
// page load is legal and almost always a mistake, so it warns.
func (v *validator) checkViewRequest(view *View, ref *UseRef, scope *Scope) {
	v.checkUseRef(view.File, "request", ref, scope)

	target, ok := v.cfg.Request[ref.Use]
	if !ok || target.IsSafe() {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityWarning,
		File:     view.File,
		Summary: fmt.Sprintf("request %q is a %s and runs automatically when this view loads",
			ref.Use, target.MethodOrDefault()),
		Detail: "Opening the page, refreshing it, or a browser restoring the tab\nwould all fire it.",
		Hint:   "If that is deliberate, ignore this. Otherwise move it behind a button.",
	})
}

// checkWidget validates one widget and its columns.
func (v *validator) checkWidget(view *View, w *Widget, scope *Scope) {
	file := view.File
	where := widgetLabel(w)

	switch {
	case w.Type == "":
		v.diags.Errorf(file, 0, "%s has no type", where)
	case !w.Type.IsValid():
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s has unknown type %q", where, w.Type),
			Detail:   "Known types: " + joinWidgetTypes(),
			Hint:     hintNearest(string(w.Type), widgetTypeNames()),
		})
	}

	v.checkWidgetSpan(view, w, where)

	v.checkExprInScope(file, where+" value", w.Value, scope)
	v.checkExprInScope(file, where+" visible", w.Visible, scope)
	v.checkExprInScope(file, where+" disabled", w.Disabled, scope)
	v.checkExprInScope(file, where+" source", w.Source, scope)
	// Compiled once: scope-checking and judging it separately would report a
	// syntax error in the same expression twice.
	tone := v.expr(file, where+" tone", w.Tone)
	v.checkScope(file, where+" tone", tone, scope)
	v.checkToneField(file, where, w.Tone, w.Type, tone)

	// Compiled but not scope-checked: it reads a row, the same as a column's
	// value. Without this a syntax error in it is found by nobody, and every
	// button in the table quietly loses the name of the row it acts on.
	v.exprOnly(file, where+" row_name", w.RowName)
	if !w.RowName.IsZero() && w.Type != WidgetTable {
		v.refuseUnusedField(file, where, "a row_name", "table")
	}
	if t := v.exprOf(file, where+" empty", w.Empty); t != nil {
		v.checkScope(file, where+" empty", t, scope)
	}
	v.checkPlainText(file, where, map[string]string{fieldLabel: w.Label})

	if w.Type == WidgetTable && w.Source.IsZero() {
		v.diags.Errorf(file, 0, "%s is a table but has no source to iterate", where)
	}
	if w.Type == WidgetButton {
		v.checkAction(file, where, w.Label, w.Action, scope)
	} else if w.IsSet() {
		v.diags.Add(notAButton(file, where))
	}

	for i := range w.Column {
		v.checkColumn(file, fmt.Sprintf("%s column %d", where, i+1), &w.Column[i], scope)
	}
	if len(w.Column) > 0 && w.Type != WidgetTable {
		v.refuseUnusedField(file, where, "columns", "table")
	}
}

// checkColumn validates one table column.
//
// Only visible is scope-checked. Value and disabled read the fields of a row,
// and klyft cannot know what a row has without running the request that
// produced it, which is also what keeps a request like rollback usable from
// a form and a table row alike.
func (v *validator) checkColumn(file, where string, c *Column, scope *Scope) {
	if c.Type != "" && !c.Type.IsValid() {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s has unknown type %q", where, c.Type),
			Hint:     hintNearest(string(c.Type), widgetTypeNames()),
		})
	}

	v.exprOnly(file, where+" value", c.Value)
	v.exprOnly(file, where+" disabled", c.Disabled)
	v.checkToneField(file, where, c.Tone, c.Type, v.expr(file, where+" tone", c.Tone))

	// visible is the one column expression klyft can check, because it is
	// answered once for the whole table before any row exists. A column reading
	// a row here evaluates to an error, and an error leaves it hidden, so the
	// column would silently vanish from a config that verified clean.
	v.checkExprInScope(file, where+" visible", c.Visible, scope)
	v.checkPlainText(file, where, map[string]string{fieldLabel: c.Label})

	switch {
	case c.Type == WidgetButton:
		v.checkActionShape(file, where, c.Label, c.Action)
		v.checkKlyftPrefill(file, where, c.Action, nil)
		if target, ok := v.cfg.Request[c.Request]; ok {
			v.checkWiredNames(file, where, target.Input, c.Input, target.File)
		}
	case c.IsSet():
		v.diags.Add(notAButton(file, where))
	}

	if c.IsSet() {
		// Compiled but not scope-checked, like everything else in a column: the
		// row's fields are unknowable here. A confirm that fails to compile
		// renders empty, and an empty confirm is a destructive button with
		// nothing in front of it.
		v.exprOf(file, where+" confirm", c.Confirm)
		for _, name := range sortedMapKeys(c.Input) {
			v.exprOnly(file, fmt.Sprintf("%s input %q", where, name), c.Input[name])
		}
	}
}

// checkToneField checks a tone in the order that reports one mistake rather
// than two: a tone on something that never draws one is the whole finding, and
// correcting a value nothing reads is not worth telling anyone to do.
func (v *validator) checkToneField(file, where string, tone Expr, kind WidgetType, t *eval.Template) {
	if tone.IsZero() {
		return
	}
	if kind != WidgetBadge {
		v.refuseUnusedField(file, where, "a tone", "badge")
		return
	}
	v.checkTone(file, where, t)
}

// checkTone refuses a tone that can never draw a colour.
//
// Only a tone written out in the file is judged, never one that is computed.
// An empty dependency list would not be enough: now() reads no name and still
// answers differently every time, so a check built on that would decide from
// the clock. A tone built from a row is left alone, since what it comes out as
// is not knowable here.
func (v *validator) checkTone(file, where string, t *eval.Template) {
	if t == nil {
		return
	}
	got, ok := t.LiteralString()
	if !ok || IsTone(got) {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  fmt.Sprintf("%s tone is always %q, which klyft does not draw", where, got),
		Detail:   "Tones are " + strings.Join(Tones, ", ") + ".",
		Hint:     hintNearest(got, Tones),
	})
}

// refuseUnusedField refuses a field its type never reads, rather than ignoring
// it: a line that does nothing should fail at load.
func (v *validator) refuseUnusedField(file, where, field, needs string) {
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  fmt.Sprintf("%s sets %s but is not a %s", where, field, needs),
		Detail:   fmt.Sprintf("Only a %s reads %s, so this line would do nothing.", needs, field),
		Hint:     fmt.Sprintf("Set type = %q, or drop it.", needs),
	})
}

// checkWidgetSpan keeps a widget's width inside the grid.
//
// Rejected rather than clamped. A span of 20 means the author expected
// something klyft cannot give, and silently rendering it full width would look
// like it worked.
func (v *validator) checkWidgetSpan(view *View, w *Widget, where string) {
	if w.Span == 0 || (w.Span >= 1 && w.Span <= Columns) {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     view.File,
		Summary:  fmt.Sprintf("%s has span %d", where, w.Span),
		Detail:   fmt.Sprintf("A view is %d columns wide, so a span runs from 1 to %d.", Columns, Columns),
		Hint:     "Omit span for the full width.",
	})
}

// joinElementTypes and friends render the catalogs for diagnostics.
func joinElementTypes() string { return strings.Join(elementTypeNames(), ", ") }

func joinWidgetTypes() string { return strings.Join(widgetTypeNames(), ", ") }

func elementTypeNames() []string { return typeNames(ElementTypes) }

func widgetTypeNames() []string { return typeNames(WidgetTypes) }

// typeNames lists a catalog as sorted plain strings, for a diagnostic that says
// what klyft does have and suggests the nearest of them.
func typeNames[T ~string](in []T) []string {
	out := make([]string, 0, len(in))
	for _, t := range in {
		out = append(out, string(t))
	}
	slices.Sort(out)
	return out
}

// widgetLabel names a widget in a diagnostic.
//
// A widget has no id, so the author's label is the only handle they have on it.
// The type beats an index, which counts blocks the reader would have to count
// too.
func widgetLabel(w *Widget) string {
	if w.Label != "" {
		return fmt.Sprintf("%s %q", BlockWidget, w.Label)
	}
	if w.Type != "" {
		return string(BlockWidget) + " " + string(w.Type)
	}
	return string(BlockWidget)
}
