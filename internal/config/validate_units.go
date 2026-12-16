package config

import (
	"fmt"
	"maps"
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
	scope := v.base(file, k.Constants)
	v.checkInputDecls(file, k.Input, k.InputOrder, scope)

	// Which names in this klyft's scope carry a secret element's value, gathered
	// as the steps declare them, so meta can be refused the ones that do.
	secret := make(map[string]bool)

	for _, ref := range k.Blocks {
		switch ref.Kind {
		case BlockCompute:
			v.compute(file, ref, k.Compute, scope, secret)
		case BlockRequest:
			if ref.Index < len(k.Request) {
				v.checkKlyftRequest(k, &k.Request[ref.Index], scope)
				v.requestSecrets(&k.Request[ref.Index], secret)
			}
		case BlockStep:
			if ref.Index < len(k.Step) {
				step := &k.Step[ref.Index]
				if step.Inline != nil {
					v.checkExprInScope(file, "step visible", step.Visible, scope)
					v.formBlocks(step.Inline, scope)
					v.markFormSecrets(step.Inline, secret)
					continue
				}
				v.checkStep(file, step, scope)
				if form, ok := v.cfg.Form[step.Form]; ok {
					local := secretInputs(form.Input, form.InputOrder, step.Input, secret)
					v.markFormSecrets(form, local)
					maps.Copy(secret, secretScope{names: local}.outputs(form.Output))
				}
			}
		}
	}

	if len(k.Step) == 0 && len(k.Submit) == 0 {
		v.diags.Errorf(file, 0, "klyft has neither steps nor submit, so it does nothing")
	}

	// Cloned before the submits declare anything: checkUseRef below mutates
	// scope, and the title is checked against what the steps collected.
	collected := scope.Clone()

	// Submit runs after every step, so it sees the final scope.
	v.checkReview(k, collected, secret)
	for _, ref := range k.Submission {
		if ref.Kind == BlockCompute {
			v.compute(file, ref, k.Compute, scope, secret)
			continue
		}
		i := ref.Index
		v.checkUseRef(file, fmt.Sprintf("submit %d", i+1), &k.Submit[i], scope)
		v.requestSecrets(&k.Submit[i], secret)
	}

	v.checkKlyftMeta(k, collected, scope, secret)
	v.checkResultFields(k)
}

func (v *validator) checkResultFields(k *Klyft) {
	labels := make(map[string]bool)
	for _, name := range k.MetaKeys() {
		labels[name] = true
	}
	for i, name := range k.Copy {
		if !labels[name] {
			v.diags.Errorf(k.File, 0, "copy names unknown result %q", name)
		}
		if slices.Contains(k.Copy[:i], name) {
			v.diags.Errorf(k.File, 0, "duplicate copy result %q", name)
		}
	}
	for i := range k.Submit {
		for _, label := range k.Submit[i].OnceOrder {
			if labels[label] || strings.TrimSpace(label) == "" {
				v.diags.Errorf(k.File, 0, "one-time result %q needs a unique, nonempty label", label)
			}
			labels[label] = true
		}
	}
}

// refuseSecretInMeta refuses a meta entry that reads a secret element's value.
//
// The same channel and the same reason [meta] refuses a credential: meta is
// sent to the browser and kept in its storage, so a token named here outlives
// the run and prints in full on the result screen.
func (v *validator) refuseSecretInMeta(file, name string, t *eval.Template, secret map[string]bool) {
	if len(secret) == 0 {
		return
	}
	for _, f := range t.Deps() {
		if !secret[f] {
			continue
		}
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s reads %q, which carries a secret element", metaWhere(name), f),
			Detail: "Meta is sent to the browser and kept in its storage, so a secret named\n" +
				"here outlives the run and prints in full on the result screen.",
			Hint: "Describe what happened, not what it authenticated with.",
		})
		return
	}
}

// checkKlyftMeta checks each half of a meta block against the scope it will
// actually have when it renders. See Klyft.Meta.
func (v *validator) checkKlyftMeta(k *Klyft, collected, final *Scope, secret map[string]bool) {
	for _, name := range k.MetaOrder {
		t := v.metaExpr(k.File, name, k.Meta[name])
		if t == nil {
			continue
		}
		v.refuseSecretInMeta(k.File, name, t, secret)
		// The title is the one key that renders before the submits do.
		scope := final
		if name == MetaTitle {
			scope = collected
		}
		v.checkScope(k.File, metaWhere(name), t, scope)
	}
}

// checkKlyftRequest validates a request block between a klyft's steps.
func (v *validator) checkKlyftRequest(k *Klyft, ref *UseRef, scope *Scope) {
	v.checkUseRef(k.File, "request", ref, scope)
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
		if v.failedUnit(DirForms, s.Form) {
			return
		}
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s uses form %q, which does not exist", where, s.Form),
			Hint:     hintNearest(s.Form, sortedFormIDs(v.cfg)),
		})
		return
	}

	v.checkExprInScope(file, where+" visible", s.Visible, scope)
	v.checkDeclaredInputs(file, where, form.Input, s.Input, scope, form.File, directInputs)
	v.checkStepWiresEverything(file, where, form, s)

	for _, name := range sortedMapKeys(form.Output) {
		v.declare(file, scope, name, fromStep+" "+s.Form)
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

	scope := v.base(view.File, view.Constants)
	seen := map[string]bool{}
	secret := make(map[string]bool)
	for _, ref := range view.Blocks {
		switch ref.Kind {
		case BlockRequest:
			if ref.Index < len(view.Request) {
				v.checkViewRequest(view, &view.Request[ref.Index], scope)
				v.requestSecrets(&view.Request[ref.Index], secret)
			}
		case BlockCompute:
			v.compute(view.File, ref, view.Compute, scope, secret)
		case BlockSection:
			section := view.Section[ref.Index]
			if section.Title == "" {
				v.diags.Errorf(view.File, 0, "section requires a title")
			}
			v.checkPlainText(view.File, "section", map[string]string{"title": section.Title, "description": section.Description})
		case BlockElement:
			e := &view.Element[ref.Index]
			if e.Span < 0 || e.Span > Columns {
				v.diags.Errorf(view.File, 0, "element %q has invalid span", e.Name)
			}
			v.checkElement(&Form{File: view.File}, e, scope, seen)
			v.filterSecrets(view.File, e, secret)
		case BlockWidget:
			if ref.Index < len(view.Widget) {
				v.checkWidget(view, &view.Widget[ref.Index], scope)
				v.widgetSecrets(view.File, &view.Widget[ref.Index], secret)
			}
		}
	}
}

// checkViewRequest validates a request block on a view.
func (v *validator) checkViewRequest(view *View, ref *UseRef, scope *Scope) {
	v.checkUseRef(view.File, "request", ref, scope)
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

	row := rowScope(scope)
	perItem := scope
	if w.Type.IteratesRows() {
		perItem = row
	}
	v.checkExprInScope(file, where+" value", w.Value.Expr, perItem)
	v.checkExprInScope(file, where+" href", w.Href, scope)
	if w.Type == WidgetLink && w.Href.IsZero() {
		v.diags.Errorf(file, 0, "%s requires href", where)
	}
	if w.PageSize < 0 || (w.PageSize != 0 && w.Type != WidgetTable) {
		v.diags.Errorf(file, 0, "%s needs a positive page_size on a table", where)
	}
	v.checkExprInScope(file, where+" visible", w.Visible, scope)
	v.checkDisabled(file, where, w.Type, w.Disabled, scope)
	v.checkExprInScope(file, where+" source", w.Source.Expr, scope)
	v.checkExprInScope(file, where+" max", w.Max.Expr, scope)
	v.checkExprInScope(file, where+" min", w.Min.Expr, scope)
	// Compiled once: scope-checking and judging it separately would report a
	// syntax error in the same expression twice.
	tone := v.expr(file, where+" tone", w.Tone)
	if w.Type == WidgetSparkline {
		perItem = scope
	}
	v.checkScope(file, where+" tone", tone, perItem)
	v.checkToneField(file, where, w.Tone, w.Type, tonedWidgets, tone)
	v.checkExprInScope(file, where+" row_name", w.RowName, row)
	if t := v.exprOf(file, where+" empty", w.Empty); t != nil {
		v.checkScope(file, where+" empty", t, scope)
	}
	v.checkPlainText(file, where, map[string]string{fieldLabel: w.Label})

	v.checkWidgetFieldsApply(file, where, w, scope)

	for i := range w.Column {
		v.checkColumn(file, fmt.Sprintf("%s column %d", where, i+1), &w.Column[i], scope)
	}
}

// checkWidgetFieldsApply refuses the fields a widget's type never reads, and
// requires the ones it cannot work without.
//
// Separate from the compiling above because it asks a different question: not
// whether a line is well formed, but whether this type has any use for it. A
// line that does nothing should fail at load rather than be quietly ignored.
func (v *validator) checkWidgetFieldsApply(file, where string, w *Widget, scope *Scope) {
	v.checkDisplayFields(file, where, w)
	if !w.RowName.IsZero() && !slices.Contains(namedRowWidgets, w.Type) {
		v.refuseUnusedFieldOneOf(file, where, "a row_name", namedRowWidgets)
	}
	switch {
	case w.Source.IsZero() && w.Type.TakesSource():
		v.diags.Errorf(file, 0, "%s is a %s but has no source to iterate", where, w.Type)
	case !w.Source.IsZero() && !w.Type.TakesSource():
		v.refuseUnusedFieldOneOf(file, where, "a source", sourcedWidgets)
	}
	v.checkMaxField(file, where, w)

	if w.Type == WidgetButton {
		v.checkAction(file, where, w.Label, w.Action, scope)
	} else if w.IsSet() {
		v.diags.Add(notAButton(file, where))
	}
	if len(w.Column) > 0 && w.Type != WidgetTable {
		v.refuseUnusedField(file, where, "columns", "table")
	}
}

// checkToneField checks a tone in the order that reports one mistake rather
// than two: a tone on something that never draws one is the whole finding, and
// correcting a value nothing reads is not worth telling anyone to do.
func (v *validator) checkToneField(
	file, where string, tone Expr, kind WidgetType, allowed []WidgetType, t *eval.Template,
) {
	if tone.IsZero() {
		return
	}
	if !slices.Contains(allowed, kind) {
		v.refuseUnusedFieldOneOf(file, where, "a tone", allowed)
		return
	}
	v.checkTone(file, where, t)
}

// tonedWidgets are the types that draw a tone: the badge it colours, and the
// two that fill a track with it.
var tonedWidgets = []WidgetType{WidgetBadge, WidgetProgress, WidgetBar, WidgetStat, WidgetText, WidgetSparkline}

// namedRowWidgets are the types that call one item of their source something:
// the button in a table row, the label beside a bar, and what a sparkline's
// tooltip says a point is.
var namedRowWidgets = []WidgetType{WidgetTable, WidgetBar, WidgetSparkline}

// checkMaxField checks the scale a proportion is drawn against, in the same
// order as a tone: a max on something that never measures is the whole finding.
func (v *validator) checkMaxField(file, where string, w *Widget) {
	v.checkScaleBound(file, where, w.Type, "max", w.Max, scaledWidgets)
	v.checkScaleBound(file, where, w.Type, "min", w.Min, framedWidgets)

	// Required, not merely accepted. A proportion needs both numbers, and only
	// the two that draw one are missing something without it.
	if w.Max.IsZero() && w.Type.MeasuresAgainstMax() {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s is a %s but has no max to measure against", where, w.Type),
			Detail: "A proportion needs both numbers. klyft will not assume 100, or the\n" +
				"largest value present, because either would be klyft deciding what\n" +
				"the value is out of.",
			Hint: "Set max to the total, for example max = \"{{ disk.total }}\".",
		})
	}
	if w.Value.IsZero() && (w.Type.MeasuresAgainstMax() || w.Type == WidgetSparkline) {
		v.diags.Errorf(file, 0, "%s is a %s but has no value to draw", where, w.Type)
	}
}

// checkScaleBound refuses one end of a scale on a type that never reads it, and
// refuses one written as text on a type that does.
//
// A bound written as plain text is a string at run time, and a string is never
// a number here. The widget then draws nothing and says nothing, and
// `max = "100"` is the natural thing to type.
func (v *validator) checkScaleBound(
	file, where string, kind WidgetType, field string, bound Value, allowed []WidgetType,
) {
	if bound.IsZero() {
		return
	}
	if !slices.Contains(allowed, kind) {
		v.refuseUnusedFieldOneOf(file, where, "a "+field, allowed)
		return
	}

	text, literal := bound.Literal.(string)
	if t := v.exprOf(file, where+" "+field, bound); t != nil {
		text, literal = t.LiteralString()
	}
	if literal {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s %s is the text %q, not a number", where, field, text),
			Detail: "A scale has to evaluate to a number. Written as plain text it\n" +
				"stays text, and the widget draws its empty state instead.",
			Hint: fmt.Sprintf("Write it as an expression: %s = \"{{ %s }}\".", field, text),
		})
	}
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

// refuseUnusedFieldOneOf is refuseUnusedField where more than one type reads
// the field, so naming a single replacement would be picking one for the author.
func (v *validator) refuseUnusedFieldOneOf(file, where, field string, kinds []WidgetType) {
	list := joinOr(typeNames(kinds))
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  fmt.Sprintf("%s sets %s, which only a %s reads", where, field, list),
		Detail:   "This line would do nothing on this type.",
		Hint:     fmt.Sprintf("Set type to a %s, or drop the line.", list),
	})
}

// joinOr writes a list the way a sentence would.
func joinOr(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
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

func (v *validator) checkDisplayFields(file, where string, w *Widget) {
	if w.Type == WidgetLink && w.Value.IsZero() {
		v.diags.Errorf(file, 0, "%s link requires value", where)
	}
	if w.Type != WidgetLink && (w.NewTab || !w.Href.IsZero()) {
		v.diags.Errorf(file, 0, "%s needs type link for href or new_tab", where)
	}
	if w.Unit != "" && w.Type != WidgetStat && !slices.Contains(scaledWidgets, w.Type) {
		v.diags.Errorf(file, 0, "%s needs a numeric widget for unit", where)
	}
}
