package config

import (
	"fmt"
	"maps"
	"strings"

	"github.com/ImGajeed76/klyft/internal/eval"
)

// Follow names across explicit interfaces. A renamed or computed answer
// still carries the secret even if it passed through another file.
func secretInputs(declarations map[string]InputDecl, order []string, wiring map[string]Expr, outer map[string]bool) map[string]bool {
	local := make(map[string]bool)
	for _, name := range order {
		if expr := wiring[name]; !expr.IsZero() {
			local[name] = dependsOnSecret(expr, outer)
		} else {
			local[name] = dependsOnSecret(declarations[name].Default.Expr, local)
		}
	}
	return local
}

func dependsOnSecret(expr Expr, names map[string]bool) bool {
	return secretScope{names: names}.reads(expr)
}

// A poll mixes declared outputs with public response fields. Check the
// particular outputs read instead of treating every status read as secret.
type secretScope struct {
	names map[string]bool
	poll  map[string]bool
}

func (s secretScope) reads(expr Expr) bool {
	if expr.IsZero() || len(s.names)+len(s.poll) == 0 {
		return false
	}
	t, err := eval.Compile(string(expr))
	if err != nil {
		return false
	}
	for key := range s.poll {
		if t.ReadsMember(BuiltinPoll, key) {
			return true
		}
	}
	return readsNames(t, s.names)
}

func (s secretScope) outputs(output map[string]Expr) map[string]bool {
	result := make(map[string]bool)
	for name, expr := range output {
		if s.reads(expr) {
			result[name] = true
		}
	}
	return result
}

func (v *validator) requestSecrets(call *UseRef, outer map[string]bool) {
	if len(outer) == 0 {
		return
	}
	target := call.Target
	local := outer
	if target == nil {
		target = v.cfg.Request[call.Use]
		if target == nil {
			return
		}
		local = secretInputs(target.Input, target.InputOrder, call.Input, outer)
	}
	result := v.checkResultSecrets(target, local)
	maps.Copy(outer, result.outputs(target.Output))
}

func (v *validator) checkResultSecrets(target *Request, local map[string]bool) secretScope {
	result := secretScope{names: local}
	// Authored failures also enter the browser's run history.
	if result.reads(target.Response.Error) {
		v.diags.Errorf(target.File, 0, "response error reads a value that carries a secret element")
	}
	if p := target.Poll; p != nil && p.Send == nil {
		if poll := v.cfg.Request[p.Use]; poll != nil {
			inputs := secretInputs(poll.Input, poll.InputOrder, p.Input, local)
			result.poll = secretScope{names: inputs}.outputs(poll.Output)
		}
	}
	if target.Poll != nil && result.reads(target.Poll.Error) {
		v.diags.Errorf(target.File, 0, "poll error reads a value that carries a secret element")
	}
	for _, key := range target.MetaOrder {
		if result.reads(target.Meta[key]) {
			v.diags.Errorf(target.File, 0, "meta %q reads a value that carries a secret element", key)
		}
	}
	return result
}

func carriesSecret(e *Element, names map[string]bool) bool {
	return e.Type == ElementSecret || dependsOnSecret(e.Default.Expr, names) || dependsOnSecret(e.Options.Expr, names)
}

func (v *validator) filterSecrets(file string, e *Element, names map[string]bool) {
	secret := carriesSecret(e, names)
	if e.URL && (secret || dependsOnSecret(e.OptionKey, names)) {
		v.diags.Errorf(file, 0, "element %q cannot put a secret in the URL", e.Name)
	}
	if secret {
		names[e.Name] = true
	}
	v.elementLinkSecrets(file, e, names)
}

func (v *validator) markFormSecrets(f *Form, names map[string]bool) {
	for _, ref := range f.Blocks {
		switch ref.Kind {
		case BlockElement:
			e := &f.Element[ref.Index]
			if carriesSecret(e, names) {
				names[e.Name] = true
			}
			v.elementLinkSecrets(f.File, e, names)
		case BlockCompute:
			if dependsOnSecret(f.Compute[ref.Index][ref.Name].Expr, names) {
				names[ref.Name] = true
			}
		case BlockRequest:
			v.requestSecrets(&f.Request[ref.Index], names)
		}
	}
}

func (v *validator) widgetSecrets(file string, w *Widget, names map[string]bool) {
	if len(names) == 0 {
		return
	}
	where := widgetLabel(w)
	v.proseSecrets(file, where, w.Empty, names)
	if w.Type == WidgetText {
		v.proseSecrets(file, where, w.Value, names)
	}
	v.actionSecrets(file, where, w.Action, w.Href, names)
	if len(w.Column) == 0 {
		return
	}
	row := maps.Clone(names)
	row[BuiltinRow] = dependsOnSecret(w.Source.Expr, names)
	delete(row, BuiltinIndex)
	for i := range w.Column {
		c := &w.Column[i]
		column := fmt.Sprintf("%s column %d", where, i+1)
		v.actionSecrets(file, column, c.Action, c.Href, row)
		for j, a := range c.Actions {
			v.actionSecrets(file, fmt.Sprintf("%s action %d", column, j+1), a.Action, "", row)
		}
	}
}

func (v *validator) actionSecrets(file, where string, action Action, href Expr, names map[string]bool) {
	v.proseSecrets(file, where, action.Confirm, names)
	if dependsOnSecret(href, names) {
		v.diags.Errorf(file, 0, "%s href cannot put a secret in the URL", where)
	}
	for _, name := range sortedMapKeys(action.Input) {
		if dependsOnSecret(action.Input[name], names) {
			v.diags.Errorf(file, 0, "%s input %q cannot put a secret in the URL", where, name)
		}
	}
	if action.Target != nil {
		v.checkResultSecrets(action.Target, names)
	}
}

func (v *validator) elementLinkSecrets(file string, e *Element, names map[string]bool) {
	if len(names) == 0 {
		return
	}
	where := fmt.Sprintf("element %q", e.Name)
	v.proseSecrets(file, where, e.Help, names)
	v.proseSecrets(file, where, e.Text, names)
	for _, key := range sortedMapKeys(e.Messages) {
		v.proseSecrets(file, where, e.Messages[key], names)
	}
	for _, rule := range e.Validate {
		v.proseSecrets(file, where, rule.Message, names)
	}
}

func (v *validator) proseSecrets(file, where string, value Value, names map[string]bool) {
	src := string(value.Expr)
	if !strings.Contains(src, "](") {
		return
	}
	t, err := eval.Compile(src)
	if err != nil {
		return
	}
	for _, dep := range t.LinkDeps() {
		if names[dep] {
			v.diags.Errorf(file, 0, "%s inline link cannot put a secret in the URL", where)
			return
		}
	}
}
