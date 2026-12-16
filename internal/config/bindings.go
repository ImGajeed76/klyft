package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ImGajeed76/klyft/internal/eval"
)

// BuiltinGlobal exposes only the public data in the root constants table.
const BuiltinGlobal = "global"

// LocalScope starts an isolated unit with only its own data and global constants.
func (g *Global) LocalScope(constants map[string]any) eval.Scope {
	scope := make(eval.Scope, len(constants)+1)
	maps.Copy(scope, constants)
	if g != nil {
		scope[BuiltinGlobal] = g.Constants
	}
	return scope
}

func (v *validator) checkData(file, name string, x any) {
	switch data := x.(type) {
	case map[string]any:
		for _, key := range sortedMapKeys(data) {
			v.checkData(file, name+"."+key, data[key])
		}
	case string:
		if strings.Contains(data, exprOpen) {
			v.diags.Errorf(file, 0, "%s cannot contain expressions", name)
		}
	default:
		if list, ok := eval.List(x); ok {
			for _, el := range list {
				v.checkData(file, name, el)
			}
		}
	}
}

func (v *validator) base(file string, constants map[string]any) *Scope {
	s := NewScope()
	v.checkData(file, "constants", constants)
	for _, name := range sortedMapKeys(constants) {
		v.refuseSuppliedName(file, "constant", name)
		v.declare(file, s, name, "constant")
	}
	s.constants = constants
	return s
}

func (v *validator) declare(file string, s *Scope, name, where string) {
	if name == BuiltinGlobal {
		v.diags.Errorf(file, 0, "%s cannot declare reserved name %q", where, name)
	}
	if _, ok := s.constants[name]; ok {
		v.diags.Errorf(file, 0, "%s overwrites local constant %q declared in [constants]", where, name)
	}
	s.Declare(name, where)
}

func (v *validator) compute(file string, ref BlockRef, blocks []Compute, scope *Scope, secret map[string]bool) {
	if !validName(ref.Name) {
		v.diags.Errorf(file, 0, "invalid compute name %q", ref.Name)
		return
	}
	v.refuseSuppliedName(file, BlockCompute, ref.Name)
	where := fmt.Sprintf("compute %q", ref.Name)
	t := v.exprOf(file, where, blocks[ref.Index][ref.Name])
	v.checkScope(file, where, t, scope)
	if secret != nil && readsNames(t, secret) {
		secret[ref.Name] = true
	}
	v.declare(file, scope, ref.Name, BlockCompute)
}

func readsNames(t *eval.Template, names map[string]bool) bool {
	if t == nil {
		return false
	}
	return slices.ContainsFunc(t.Deps(), func(name string) bool { return names[name] })
}

func (v *validator) checkReview(k *Klyft, scope *Scope, secret map[string]bool) {
	check := func(where string, e Expr) {
		t := v.expr(k.File, where, e)
		v.checkScope(k.File, where, t, scope)
		if readsNames(t, secret) {
			v.diags.Errorf(k.File, 0, "%s reads a value that carries a secret element", where)
		}
	}
	switch rows := k.Review.(type) {
	case nil, bool:
	case map[string]any:
		for _, name := range k.ReviewOrder {
			value, ok := rows[name].(string)
			if !ok {
				v.diags.Errorf(k.File, 0, "review %q must be a string", name)
				continue
			}
			check("review "+name, Expr(value))
		}
	default:
		v.diags.Errorf(k.File, 0, "review must be a boolean or a table")
	}
	b := k.Button
	v.checkPlainText(k.File, "button", map[string]string{fieldLabel: b.Label})
	check("button confirm", b.Confirm.Expr)
	v.checkIcon(k.File, "button", b.Icon)
	if b.Style != "" && !slices.Contains(ButtonStyles, b.Style) {
		v.diags.Errorf(k.File, 0, "button has unknown style %q", b.Style)
	}
}

func rowScope(parent *Scope) *Scope {
	s := parent.Clone()
	s.Declare(BuiltinRow, "row")
	s.Declare(BuiltinIndex, "row")
	return s
}

func (v *validator) checkColumn(file, where string, c *Column, scope *Scope) {
	row := rowScope(scope)
	if c.Type != "" && !c.Type.DrawsInACell() {
		v.diags.Errorf(file, 0, "%s has unknown type %q", where, c.Type)
	}
	if !slices.Contains([]string{"", "left", "center", "right"}, c.Align) {
		v.diags.Errorf(file, 0, "%s has invalid align %q", where, c.Align)
	}
	v.checkPlainText(file, where, map[string]string{fieldLabel: c.Label})
	v.checkExprInScope(file, where+" visible", c.Visible, scope)
	v.checkExprInScope(file, where+" value", c.Value.Expr, row)
	v.checkDisabled(file, where, c.Type, c.Disabled, row)
	v.checkExprInScope(file, where+" sort_by", c.SortBy, row)
	v.checkExprInScope(file, where+" href", c.Href, row)
	v.checkExprInScope(file, where+" max", c.Max.Expr, row)
	tone := v.expr(file, where+" tone", c.Tone)
	v.checkScope(file, where+" tone", tone, row)
	kind := c.Type
	if kind == "" {
		kind = WidgetText
	}
	v.checkToneField(file, where, c.Tone, kind, []WidgetType{WidgetBadge, WidgetProgress, WidgetText}, tone)
	switch {
	case c.Type == WidgetButton:
		v.checkAction(file, where, c.Label, c.Action, row)
	case c.IsSet():
		v.diags.Add(notAButton(file, where))
	case c.Type == WidgetLink && c.Href.IsZero():
		v.diags.Errorf(file, 0, "%s requires href", where)
	case c.Type == WidgetProgress && (c.Max.IsZero() || c.Value.IsZero()):
		v.diags.Errorf(file, 0, "%s progress requires value and max", where)
	}
	v.checkColumnFields(file, where, c)
	v.checkActions(file, where, c, row)
}

func (v *validator) checkActions(file, where string, c *Column, row *Scope) {
	if c.Type != WidgetActions {
		if len(c.Actions) > 0 || c.Display != "" {
			v.diags.Errorf(file, 0, "%s needs type actions", where)
		}
		return
	}
	if len(c.Actions) == 0 || !slices.Contains([]string{"", "buttons", "icons", "menu"}, c.Display) {
		v.diags.Errorf(file, 0, "%s needs actions and a valid display", where)
	}
	for i, a := range c.Actions {
		label := fmt.Sprintf("%s action %d", where, i+1)
		if c.Display == "icons" && a.Icon == "" {
			v.diags.Errorf(file, 0, "%s requires an icon", label)
		}
		v.checkExprInScope(file, label+" disabled", a.Disabled, row)
		v.checkPlainText(file, label, map[string]string{fieldLabel: a.Label})
		v.checkAction(file, label, a.Label, a.Action, row)
	}
}

func (v *validator) checkColumnFields(file, where string, c *Column) {
	if (!c.Href.IsZero() || c.NewTab) && c.Type != WidgetLink {
		v.diags.Errorf(file, 0, "%s needs type link for href or new_tab", where)
	}
	if c.Type == WidgetLink && c.Value.IsZero() {
		v.diags.Errorf(file, 0, "%s link requires value", where)
	}
	if c.Type != WidgetProgress && (!c.Max.IsZero() || c.Unit != "") {
		v.diags.Errorf(file, 0, "%s needs type progress for max or unit", where)
	}
	if c.Type == WidgetProgress {
		v.checkScaleBound(file, where, c.Type, "max", c.Max, scaledWidgets)
	}
	if c.Sortable && c.SortBy.IsZero() && c.Value.IsZero() {
		v.diags.Errorf(file, 0, "%s needs a value or sort_by to sort", where)
	}
}
