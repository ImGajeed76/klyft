package config

import (
	"fmt"
	"strings"
)

// Validation of form files: the controls a form draws and the interface it
// presents to the step that renders it.

// checkForm validates a form and returns the names it exports.
func (v *validator) checkForm(f *Form) {
	file := f.File
	scope := NewScope()

	v.checkInputDecls(file, f.Input, scope)

	elementNames := make(map[string]bool)

	for _, ref := range f.Blocks {
		switch ref.Kind {
		case BlockElement:
			if ref.Index >= len(f.Element) {
				continue
			}
			v.checkElement(f, &f.Element[ref.Index], scope, elementNames)

		case BlockRequest:
			if ref.Index >= len(f.Request) {
				continue
			}
			v.checkUseRef(file, "request", &f.Request[ref.Index], scope)
			v.checkRedrawnRequestIsRead(file, "a form never runs while it draws", &f.Request[ref.Index])
		}
	}

	for _, name := range sortedMapKeys(f.Output) {
		v.checkExprInScope(file, fmt.Sprintf("output %q", name), f.Output[name], scope)
	}
}

// checkElement validates one form control and declares the name it produces.
func (v *validator) checkElement(f *Form, e *Element, scope *Scope, seen map[string]bool) {
	file := f.File
	where := fmt.Sprintf("element %q", e.Name)
	if e.Name == "" {
		where = "element " + string(e.Type)
	}

	v.checkElementType(file, where, e, seen)
	v.checkElementOptions(file, where, e)

	// Everything on the element reads the scope as it stands before this
	// element declares its own name, so a field cannot reference itself.
	v.checkExprInScope(file, where+" options", e.Options, scope)
	v.checkExprInScope(file, where+" visible", e.Visible, scope)
	v.checkExprInScope(file, where+" disabled", e.Disabled, scope)
	if t := v.exprOf(file, where+" text", e.Text); t != nil {
		v.checkScope(file, where+" text", t, scope)
	}
	if t := v.exprOf(file, where+" help", e.Help); t != nil {
		v.checkScope(file, where+" help", t, scope)
	}
	v.checkPlainText(file, where, map[string]string{
		fieldLabel:    e.Label,
		"placeholder": e.Placeholder,
	})
	if t := v.exprOf(file, where+" default", e.Default); t != nil {
		v.checkScope(file, where+" default", t, scope)
	}

	v.checkValidateRules(file, where, e, scope)

	if e.NamesAValue() {
		seen[e.Name] = true
		scope.Declare(e.Name, fromElement)
	}
}

// checkStepWiresEverything makes a form's inputs a parameter list.
//
// Every declared input must be wired by the step, required or not.
//
// Passing a form the accumulated scope instead would make it depend on names it
// never declared: it works until someone reuses the form from another klyft or
// renames a field two steps back, and then it breaks somewhere else with
// nothing pointing at the cause.
func (v *validator) checkStepWiresEverything(file, where string, form *Form, s *Step) {
	for _, name := range sortedMapKeys(form.Input) {
		if _, wired := s.Input[name]; wired {
			continue
		}
		decl := form.Input[name]
		if decl.AnswersItself() {
			continue
		}
		// Required inputs are already reported, with a better message.
		if decl.Required {
			continue
		}
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s does not supply input %q", where, name),
			Detail: fmt.Sprintf("%s declares it, and a form only receives what its step wires.\n"+
				"Nothing is inherited from earlier steps.", form.File),
			Hint: fmt.Sprintf("Wire it with: %s = \"{{ %s }}\"", name, name),
		})
	}
}

// checkElementType checks the type and the name it will contribute to state.
func (v *validator) checkElementType(file, where string, e *Element, seen map[string]bool) {
	switch {
	case e.Type == "":
		v.diags.Errorf(file, 0, "%s has no type", where)
	case !e.Type.IsValid():
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s has unknown type %q", where, e.Type),
			Detail:   "Known types: " + joinElementTypes(),
			Hint:     hintNearest(string(e.Type), elementTypeNames()),
		})
	}

	if !e.Type.CollectsValue() {
		return
	}
	switch {
	case e.Name == "":
		v.diags.Errorf(file, 0, "%s has no name, so nothing can read its value", where)
	case seen[e.Name]:
		v.diags.Errorf(file, 0, "duplicate element name %q", e.Name)
	}
}

// checkElementOptions checks how an element's choices are described.
func (v *validator) checkElementOptions(file, where string, e *Element) {
	if !e.Type.HasOptions() {
		if e.OptionValue != "" || e.OptionLabel != "" {
			v.diags.Warnf(file, 0, "%s is a %s, so option_value and option_label are ignored", where, e.Type)
		}
		return
	}

	if e.Options.IsZero() {
		v.diags.Errorf(file, 0, "%s needs options", where)
	}

	// option_value alone is the ordinary "show the id" config: the label falls
	// back to the value. option_label alone cannot work at all, because an
	// object with no value field named is skipped and the control comes out
	// empty.
	if e.OptionValue == "" && e.OptionLabel != "" {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  where + " sets option_label without option_value",
			Detail: "Every option would be dropped: klyft has no field to take the value\n" +
				"from, so there is nothing to submit.",
			Hint: "Add option_value, or drop both when the options are plain values.",
		})
	}
}

// checkValidateRules enforces the one structural rule about validation: only the
// first rule may carry constraint fields, because only the first is lifted into
// HTML attributes. A later one would be silently dropped by the renderer.
func (v *validator) checkValidateRules(file, where string, e *Element, scope *Scope) {
	// A rule reads the element's own value, so its own name is in scope here
	// even though it is not yet declared for later blocks.
	local := scope.Clone()
	if e.Name != "" {
		local.Declare(e.Name, fromElement)
	}

	for i := range e.Validate {
		rule := &e.Validate[i]

		if i > 0 && rule.HasConstraints() {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary: fmt.Sprintf("%s validate rule %d sets %s",
					where, i+1, strings.Join(rule.ConstraintNames(), ", ")),
				Detail: "Only the first validate rule's constraints become HTML attributes.\n" +
					"Setting them later has no effect on the browser.",
				Hint: "Move them into the first rule, or use check instead.",
			})
		}

		if rule.Check.IsZero() && !rule.HasConstraints() {
			v.diags.Errorf(file, 0, "%s validate rule %d does nothing", where, i+1)
		}

		// A pattern klyft cannot compile matches everything at run time, since
		// rejecting every value a person types would be worse. That leaves the
		// mistake invisible, so it is caught here instead.
		if src, ok := rule.Pattern.Literal.(string); ok && src != "" {
			if _, err := CompileHTMLPattern(src); err != nil {
				v.diags.Add(Diagnostic{
					Severity: SeverityError,
					File:     file,
					Summary:  fmt.Sprintf("%s validate rule %d has a pattern that will not compile", where, i+1),
					Detail:   err.Error(),
				})
			}
		}

		for _, f := range rule.Fields() {
			at := where + " validate " + f.Name
			if t := v.exprOf(file, at, f.Value); t != nil {
				v.checkScope(file, at, t, local)
			}
		}
		v.checkExprInScope(file, where+" validate "+FieldCheck, rule.Check, local)
	}
}
