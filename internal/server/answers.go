package server

import (
	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/web"
)

const (
	autoPrefix  = "_auto_"
	priorPrefix = "_prior_"
)

// A blank control can still have a previously displayed automatic key.
// Check it for removal on retry. An edit drops the automatic marker, so
// these keys can never override or join a manual selection.
func (v formValues) restorePriorSelection(field string) {
	prior := priorPrefix + field
	if keys := v.All(prior); len(keys) != 0 {
		if v.Has(autoPrefix + field) {
			v.Set(field, keys...)
		}
		delete(v, prior)
	}
}

func (s *Server) value(v config.Value, scope eval.Scope) (any, error) {
	if v.IsExpr() {
		return s.exprCache().Eval(string(v.Expr), scope)
	}
	return v.Literal, nil
}

func (s *Server) compute(scope bindings, ref config.BlockRef, blocks []config.Compute) {
	expr := blocks[ref.Index][ref.Name]
	scope.set(ref.Name, s.resolveValue(ref.Name, expr, scope))
	for names := range scope.viewDependencies {
		replaceDependency(names, ref.Name, s.readsAny(expr.Expr, names))
	}
}

func followsDefault(e *config.Element, values formValues, field string) bool {
	return !e.Default.IsZero() && (!values.Has(field) || values.Has(autoPrefix+field))
}

func applyDefault(v *web.ElementView, raw any) {
	v.Value = eval.Stringify(raw)
	v.Values = []string{v.Value}
	if list, ok := eval.List(raw); ok {
		v.Values = nil
		for _, item := range list {
			v.Values = append(v.Values, eval.Stringify(item))
		}
	}
}

func (s *Server) populateAnswer(v *web.ElementView, e *config.Element, values formValues, local bindings) {
	v.Values = values.All(v.Field)
	v.Value = values.One(v.Field)
	// htmx serializes a triggering view control before its hidden fallback.
	// A form sends the fallback first. A checked value wins in either order.
	if e.Type == config.ElementToggle || e.Type == config.ElementRadio {
		for _, value := range v.Values {
			if value != "" {
				v.Value = value
			}
		}
	}
	v.Automatic = followsDefault(e, values, v.Field)
	if v.Automatic {
		result := s.resolveValue(e.Name, e.Default, local)
		applyDefault(v, result.value)
		v.AnswerUnavailable = result.unavailable
	}
	v.Checked = toggleOn(v.Value)
	v.Collects = e.Type.CollectsValue()
	v.Answer = elementValue(e.Type, v.Values, v.Value)
	if e.Type.HasOptions() {
		s.selectOptions(v, e, values, local.values, local.failed)
	}
	if !v.ChoicesUnavailable {
		carryUnposted(v, e.Type)
	}
}

// Disabled controls and empty groups do not participate in a native form post.
func carryUnposted(v *web.ElementView, kind config.ElementType) {
	held := v.Disabled || v.LabelsUnavailable
	if held || kind == config.ElementMultiselect || kind == config.ElementRadio {
		keys := []string{""}
		if held {
			keys = v.Values
			if kind != config.ElementMultiselect || len(keys) == 0 {
				keys = []string{v.Value}
			}
		}
		for _, key := range keys {
			v.Hidden = append(v.Hidden, web.HiddenValue{Field: v.Field, Value: key})
		}
	}
}

// Carry the resolved keys on later screens. Absence would reapply a default,
// so an empty selection needs an explicit empty field just as it does on screen.
func rememberSelections(values formValues, elements []web.ElementView) {
	for i := range elements {
		e := &elements[i]
		if !config.ElementType(e.Kind).HasOptions() {
			continue
		}
		// Uncertain visibility cannot establish a new answer, but an
		// independent list can still disprove a previously selected key.
		if e.AnswerUnavailable && !e.SelectionRemoved {
			continue
		}
		if len(e.Values) == 0 {
			values.Set(e.Field, "")
		} else {
			values.Set(e.Field, e.Values...)
		}
		if e.Automatic {
			values.Set(autoPrefix+e.Field, "1")
		} else {
			delete(values, autoPrefix+e.Field)
		}
	}
}
