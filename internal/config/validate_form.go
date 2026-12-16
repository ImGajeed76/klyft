package config

import (
	"errors"
	"fmt"

	"github.com/ImGajeed76/klyft/internal/eval"
)

// Validation of form files: the controls a form draws and the interface it
// presents to the step that renders it.

// checkForm validates a form and returns the names it exports.
func (v *validator) checkForm(f *Form) {
	file := f.File
	scope := v.base(file, f.Constants)
	v.checkInputDecls(file, f.Input, f.InputOrder, scope)
	v.formBlocks(f, scope)
}

func (v *validator) formBlocks(f *Form, scope *Scope) {
	file := f.File
	elementNames := make(map[string]bool)

	for _, ref := range f.Blocks {
		switch ref.Kind {
		case BlockCompute:
			v.compute(file, ref, f.Compute, scope, nil)
		case BlockElement:
			if ref.Index >= len(f.Element) {
				continue
			}
			e := &f.Element[ref.Index]
			if e.Span != 0 || e.URL {
				v.diags.Errorf(file, 0, "span and url require a view element")
			}
			v.checkElement(f, e, scope, elementNames)

		case BlockRequest:
			if ref.Index >= len(f.Request) {
				continue
			}
			v.checkUseRef(file, "request", &f.Request[ref.Index], scope)
		}
	}

	for _, name := range sortedMapKeys(f.Output) {
		if name == BuiltinGlobal {
			v.diags.Errorf(file, 0, "output cannot declare reserved name %q", name)
		}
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
	v.checkElementOptions(file, where, e, scope)

	// Everything on the element reads the scope as it stands before this
	// element declares its own name, so a field cannot reference itself.
	v.checkExprInScope(file, where+" options", e.Options.Expr, scope)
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
		v.declare(file, scope, e.Name, fromElement)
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

func (v *validator) checkElementOptions(file, where string, e *Element, scope *Scope) {
	if !e.Type.HasOptions() {
		if !e.Options.IsZero() || e.OptionKey != "" || e.OptionLabel != "" || e.OptionDisabled != "" {
			v.diags.Errorf(file, 0, "%s does not accept options", where)
		}
		return
	}
	if e.Options.IsZero() {
		v.diags.Errorf(file, 0, "%s needs options", where)
	}
	for _, field := range []struct {
		name string
		expr Expr
	}{{"option_key", e.OptionKey}, {"option_label", e.OptionLabel}, {"option_disabled", e.OptionDisabled}} {
		v.checkExprInScope(file, where+" "+field.name, field.expr, scope, "option")
	}
	if e.Options.Literal != nil {
		v.staticOptions(file, where, e)
	}
}

func (v *validator) staticOptions(file, where string, e *Element) {
	items, ok := eval.List(e.Options.Literal)
	if !ok {
		v.diags.Errorf(file, 0, "%s options must be a list", where)
		return
	}
	if !e.OptionKey.IsZero() {
		key, err := eval.Compile(string(e.OptionKey))
		if err != nil {
			return
		}
		for _, dep := range key.Deps() {
			if dep != "option" {
				return
			}
		}
	}
	cache := eval.NewCache()
	seen := map[string]bool{}
	for _, item := range items {
		key, err := OptionKey(e, item, func(expr Expr) (any, error) { return cache.Eval(string(expr), eval.Scope{"option": item}) })
		if err != nil {
			v.diags.Errorf(file, 0, "%s: %v", where, err)
			return
		}
		if seen[key] {
			v.diags.Errorf(file, 0, "%s has duplicate option key %q", where, key)
			return
		}
		seen[key] = true
	}
}

func (v *validator) checkValidateRules(file, where string, e *Element, scope *Scope) {
	local := scope.Clone()
	if e.Name != "" {
		local.Declare(e.Name, fromElement)
	}
	fields := map[string]bool{}
	for _, f := range e.Fields() {
		fields[f.Name] = true
		v.checkExprInScope(file, where+" "+f.Name, f.Value.Expr, local)
	}
	for _, name := range sortedMapKeys(e.Messages) {
		if !fields[name] {
			v.diags.Errorf(file, 0, "%s has a message for missing constraint %q", where, name)
		}
		v.checkExprInScope(file, where+" messages "+name, e.Messages[name].Expr, local)
	}
	if src, ok := e.Pattern.Literal.(string); ok && src != "" {
		if _, err := CompileHTMLPattern(src); err != nil {
			v.diags.Errorf(file, 0, "%s has a pattern that will not compile: %v", where, err)
		}
	}
	for i, rule := range e.Validate {
		if rule.Check.IsZero() {
			v.diags.Errorf(file, 0, "%s validate rule %d does nothing without check", where, i+1)
		}
		if rule.Message.IsZero() {
			v.diags.Errorf(file, 0, "%s validate rule %d requires a message", where, i+1)
		}
		v.checkExprInScope(file, where+" validate check", rule.Check, local)
		v.checkExprInScope(file, where+" validate message", rule.Message.Expr, local)
	}
}

// OptionKey identifies an item on the wire. The caller retains the typed item.
func OptionKey(e *Element, item any, resolve func(Expr) (any, error)) (string, error) {
	key := item
	if _, ok := item.(map[string]any); ok {
		if e.OptionKey.IsZero() {
			return "", errors.New("object options require option_key")
		}
		var err error
		key, err = resolve(e.OptionKey)
		if err != nil {
			return "", fmt.Errorf("option_key: %w", err)
		}
	}
	switch key.(type) {
	case string, int, int64, uint64, float64, bool:
		if s := eval.Stringify(key); s != "" {
			return s, nil
		}
	}
	return "", errors.New("option_key must be a nonempty scalar")
}
