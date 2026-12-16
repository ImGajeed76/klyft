package server

import (
	"cmp"
	"maps"
	"slices"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/web"
)

const (
	choiceLoadError = "Could not load choices. Try again."
	choiceKeyError  = "Choices need unique, nonempty keys."
)

type optionDependencies struct {
	list, key, disabled, label bool
}

// Planning cannot know how many items the list will contain.
func (s *Server) optionReads(e *config.Element, names map[string]bool) (choices, label bool) {
	deps := s.optionDependencies(e, names)
	return deps.list || deps.key || deps.disabled, deps.label
}

func (s *Server) optionDependencies(e *config.Element, names map[string]bool) optionDependencies {
	if len(names) == 0 || !e.Type.HasOptions() {
		return optionDependencies{}
	}
	deps := optionDependencies{list: s.readsAny(e.Options.Expr, names)}
	// Only the per-item expressions bind option locally. The list itself
	// and any subsequent controls still see the outer binding.
	names = withoutNames(names, []string{"option"})
	deps.key = s.readsAny(e.OptionKey, names)
	deps.disabled = s.readsAny(e.OptionDisabled, names)
	deps.label = s.readsAny(e.OptionLabel, names)
	return deps
}

// A complete set proves membership even when an item's eligibility or
// name is unavailable. Build it before changing the posted selection.
type choiceSet struct {
	items              []any
	options            []web.OptionView
	index              map[string]int
	eligibilityUnknown bool
	labelsUnknown      bool
}

func (s *Server) loadOptions(e *config.Element, scope eval.Scope, missing optionDependencies) (choiceSet, string) {
	if missing.list {
		return choiceSet{}, choiceLoadError
	}
	raw, err := s.value(e.Options, scope)
	items, ok := eval.List(raw)
	if err != nil || !ok {
		s.log.Warn("cannot load options", "element", e.Name)
		return choiceSet{}, choiceLoadError
	}
	if len(items) == 0 {
		return choiceSet{}, ""
	}
	if missing.key {
		return choiceSet{}, choiceLoadError
	}

	set := choiceSet{
		items:              items,
		options:            make([]web.OptionView, len(items)),
		index:              make(map[string]int, len(items)),
		eligibilityUnknown: missing.disabled,
		labelsUnknown:      missing.label,
	}
	local := maps.Clone(scope)
	resolve := func(expr config.Expr) (any, error) { return s.exprCache().Eval(string(expr), local) }
	for i, item := range items {
		local["option"] = item
		key, err := config.OptionKey(e, item, resolve)
		if _, duplicate := set.index[key]; err != nil || duplicate {
			return choiceSet{}, choiceKeyError
		}
		set.index[key] = i
		option := &set.options[i]
		option.Value = key
		// Continue checking the other items. A proven disabled key must
		// still disappear when a different item cannot be evaluated.
		if !missing.disabled {
			disabled, ruleErr := s.exprCache().EvalBool(string(e.OptionDisabled), local)
			option.Disabled = disabled
			set.eligibilityUnknown = set.eligibilityUnknown || ruleErr != nil
		}
		if !set.eligibilityUnknown && !set.labelsUnknown {
			name, ok := s.targetName(e.OptionLabel, local)
			set.labelsUnknown = !ok
			option.Label = cmp.Or(name, key)
		}
	}
	return set, ""
}

// Inputs include empty fallbacks for radio and multiselect. Only a
// previously posted nonempty key can prove a selection has disappeared.
func (set choiceSet) removed(posted []string) bool {
	for _, key := range posted {
		if i, ok := set.index[key]; key != "" && (!ok || set.options[i].Disabled) {
			return true
		}
	}
	return false
}

// Select in declaration order. The browser can retain keys for retry
// without exposing unchecked objects to the next block.
func (set choiceSet) selectKeys(v *web.ElementView, kind config.ElementType, keys []string) {
	for _, key := range keys {
		if i, ok := set.index[key]; ok && !set.options[i].Disabled {
			set.options[i].Selected = true
		}
	}
	v.Value, v.Values, v.Answer = "", nil, nil
	multi := kind == config.ElementMultiselect
	var answers []any
	if multi {
		answers = make([]any, 0, len(keys))
	}
	for i, option := range set.options {
		if !option.Selected {
			continue
		}
		v.Value = option.Value
		v.Values = append(v.Values, option.Value)
		if multi {
			answers = append(answers, set.items[i])
		} else {
			v.Answer = set.items[i]
		}
	}
	if multi {
		v.Answer = answers
	}
}

func (s *Server) selectOptions(v *web.ElementView, e *config.Element, values formValues, scope eval.Scope, failed map[string]bool) {
	posted := values.All(v.Field)
	set, problem := s.loadOptions(e, scope, s.optionDependencies(e, failed))
	if problem != "" {
		holdSelection(v, posted, problem)
		return
	}
	selected := v.Values
	if e.Type != config.ElementMultiselect {
		selected = []string{v.Value}
	}
	v.SelectionRemoved = set.removed(posted)
	if v.SelectionRemoved {
		// A removed key overrides even a new, valid reactive default.
		v.Automatic = false
		v.AnswerUnavailable = false
		selected = posted
	} else if v.AnswerUnavailable {
		set.missingDefault(v, posted)
		return
	}
	if set.eligibilityUnknown {
		if v.SelectionRemoved {
			set.selectKeys(v, e.Type, posted)
			posted = v.Values
			if len(posted) == 0 {
				posted = []string{""}
			}
		}
		holdSelection(v, posted, choiceLoadError)
		return
	}
	set.selectKeys(v, e.Type, selected)
	if set.labelsUnknown {
		v.LabelsUnavailable = true
		v.Message = "Could not load option labels. Try again."
	} else {
		v.Options = set.options
	}
	if v.SelectionRemoved {
		v.Invalid = true
		v.Message = "A selected option is no longer available. Check your selection."
	}
}

// A failed suggestion says nothing about the independently verified list.
// Leave every option unselected so even the previous suggestion can be
// chosen explicitly. Only a manual edit or a recovered default supplies an
// answer, never the fallback value of a failed dependency.
func (set choiceSet) missingDefault(v *web.ElementView, posted []string) {
	if v.Disabled || set.eligibilityUnknown || set.labelsUnknown ||
		!slices.ContainsFunc(set.options, func(o web.OptionView) bool { return !o.Disabled }) {
		holdSelection(v, posted, choiceLoadError)
		return
	}
	v.Options = set.options
	v.Value, v.Values, v.Answer = "", nil, nil
	v.Invalid = true
	v.Message = "Default unavailable. Choose an option."
	for _, key := range posted {
		if key != "" {
			v.Hidden = append(v.Hidden, web.HiddenValue{Field: priorPrefix + v.Field, Value: key})
		}
	}
}

func holdSelection(v *web.ElementView, keys []string, message string) {
	v.ChoicesUnavailable = true
	v.Disabled = true
	v.Invalid = true
	v.Message = message
	v.Answer = nil
	v.Value, v.Values = "", nil
	for _, key := range keys {
		v.Hidden = append(v.Hidden, web.HiddenValue{Field: v.Field, Value: key})
		if key != "" {
			v.Values = append(v.Values, key)
			v.Value = key
		}
	}
}
