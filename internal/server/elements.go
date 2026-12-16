package server

import (
	"context"
	"maps"
	"math"
	"strconv"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

// buildElements evaluates one step's form into controls ready to draw.
//
// The form's blocks run strictly top to bottom in a single pass: a request
// block merges its outputs into the scope, and an element below it can read
// them. That is what lets a template list depend on the node chosen above it,
// and what rules out the reverse.
//
// The chain never blocks. A request missing a value it needs is skipped, its
// outputs stay unset, and the elements below simply render with nothing. That
// is why a select can be empty rather than the page refusing to draw.
// The final scope feeds [output]. The last return value tells the submit
// walk whether any collected answer or validation rule relied on a failed read.
func (s *Server) buildElements(
	ctx context.Context,
	form *config.Form, values formValues, prefix string, local bindings, exec *run.Executor,
) ([]web.ElementView, bool) {
	out := make([]web.ElementView, 0, len(form.Element))
	collectionFailed := false

	for _, ref := range form.Blocks {
		switch ref.Kind {
		case config.BlockCompute:
			s.compute(local, ref, form.Compute)
		case config.BlockRequest:
			if exec != nil && ref.Index < len(form.Request) {
				s.runFormRequest(ctx, exec, &form.Request[ref.Index], local)
			}

		case config.BlockElement:
			if ref.Index >= len(form.Element) {
				continue
			}
			e := &form.Element[ref.Index]

			view, visible, unavailable := s.buildElement(e, values, prefix, local)
			collectionFailed = collectionFailed || unavailable
			if !visible {
				continue
			}
			out = append(out, view)
		}
	}
	return out, collectionFailed
}

func toggleOn(value string) bool { return value == web.ToggleOn }

// fieldPrefix namespaces one step's controls on the wire: element names are
// form-local, so two steps may both collect a "host" and one key for both would
// let the later answer stand in for the earlier.
func fieldPrefix(step int) string { return "s" + strconv.Itoa(step) + "_" }

// fieldName is the wire name for one control. A label collects nothing and is
// never posted, so it gets no name rather than a bare prefix.
func fieldName(prefix, name string) string {
	if name == "" {
		return ""
	}
	return prefix + name
}

// elementValue gives a collected value the shape an expression expects.
//
// A browser posts every control as text, so without this a toggle is a string
// and `{{ !start_now }}` fails rather than reading false.
func elementValue(t config.ElementType, all []string, single string) any {
	switch t {
	case config.ElementMultiselect:
		return anyList(all)
	case config.ElementNumber:
		if value, ok := atofOK(single); ok && !math.IsInf(value, 0) && !math.IsNaN(value) {
			return value
		}
		return nil
	case config.ElementToggle:
		return toggleOn(single)
	default:
		return single
	}
}

func (s *Server) runFormRequest(
	ctx context.Context, exec *run.Executor, call *config.UseRef, local bindings,
) {
	res := s.runBlock(ctx, exec, call, local)
	if res != nil && res.Outcome != run.OutcomeOK && res.Outcome != run.OutcomeSkipped {
		s.log.Warn("form request", "request", call.Use, "outcome", string(res.Outcome), "message", res.Message)
	}
}

// anyList widens a slice of strings for the expression engine, which works in
// terms of any.
func anyList(in []string) []any {
	out := make([]any, 0, len(in))
	for _, v := range in {
		out = append(out, v)
	}
	return out
}

// buildElement returns the control, whether to draw it and whether a
// failed dependency prevents submission. A hidden control can still matter
// when an outage hides it and the user has already chosen a value.
func (s *Server) buildElement(
	e *config.Element, values formValues, prefix string, local bindings,
) (view web.ElementView, visible, unavailable bool) {
	scope, failed := local.values, local.failed
	field := fieldName(prefix, e.Name)
	if e.Type.HasOptions() {
		values.restorePriorSelection(field)
	}
	// Conditions see the previous binding, even if the control replaces
	// a name that was missing because an earlier request failed.
	unavailable = e.NamesAValue() && s.readsAny(e.Visible, failed)
	if !s.elementVisible(e, scope) {
		// No replacement occurred. Keep the earlier binding and add
		// only the condition that could make this control take its place.
		if e.NamesAValue() {
			for names := range local.dependencies {
				if s.readsAny(e.Visible, names) {
					names[e.Name] = true
				}
			}
		}
		return web.ElementView{}, false, unavailable
	}
	unavailable = unavailable || s.readsAny(e.Disabled, failed)

	view = web.ElementView{
		Kind:  string(e.Type),
		Name:  e.Name,
		Field: field,
		Label: e.Label,

		Placeholder: e.Placeholder,
	}

	view.Help, view.HelpProse = s.prose(e.Help, scope)
	view.Text, view.TextProse = s.prose(e.Text, scope)
	view.Disabled = s.off(e.Disabled, scope, "element disabled", e.Name)

	s.populateAnswer(&view, e, values, local)
	validationScope := withOwnValue(scope, e, &view)
	s.applyValidation(&view, e, validationScope)
	view.RequiredMessage, view.RequiredProse = s.prose(e.Messages[config.FieldRequired], validationScope)
	view.HasMessages = len(e.Messages) != 0
	if !e.NamesAValue() {
		return view, true, false
	}
	view.AnswerUnavailable = unavailable || view.ChoicesUnavailable || view.AnswerUnavailable
	s.publishControl(local, e, &view)
	// Validation can read the control's own answer.
	return view, true, failed[e.Name] || (!view.Disabled && s.validationUnavailable(e, failed))
}

// elementVisible answers whether a control is part of the form at this point.
//
// One definition, because drawing the form and reading its answers back have to
// agree: a control the form hid contributes nothing either way.
func (s *Server) elementVisible(e *config.Element, scope eval.Scope) bool {
	return s.shown(e.Visible, scope, "element visible", e.Name)
}

// shown and off answer the two optional conditions a config writes, which
// differ only in what an absent one means: a thing is shown unless it says
// otherwise, and enabled unless it says otherwise.
//
// An unreadable one is answered as an absent one, so a config mistake never
// quietly removes something the reader came for.
func (s *Server) shown(e config.Expr, scope eval.Scope, what, which string) bool {
	if e.IsZero() {
		return true
	}
	answer, readable := s.condition(e, scope, what, which)
	return !readable || answer
}

func (s *Server) off(e config.Expr, scope eval.Scope, what, which string) bool {
	answer, readable := s.condition(e, scope, what, which)
	return readable && answer
}

// condition reports what an expression answered and whether it could be read
// at all, which the two callers need to tell apart to fall back correctly.
func (s *Server) condition(
	e config.Expr, scope eval.Scope, what, which string,
) (answer, readable bool) {
	v, err := s.exprCache().EvalBool(string(e), scope)
	if err != nil {
		s.log.Warn(what, "name", which, "error", err)
		return false, false
	}
	return v, true
}

// emptyIsAnAnswer reports whether a control posting nothing has still been
// answered. A toggle posts nothing when it is off, and a multiselect when
// nothing is chosen.
func emptyIsAnAnswer(t config.ElementType) bool {
	return t == config.ElementToggle || t == config.ElementMultiselect
}

// withOwnValue copies a scope with the element's own value added.
//
// A copy: an element above this one must not see the value, and one below
// reads it only after this point.
func withOwnValue(scope eval.Scope, e *config.Element, view *web.ElementView) eval.Scope {
	if !e.NamesAValue() {
		return scope
	}
	out := make(eval.Scope, len(scope)+1)
	maps.Copy(out, scope)
	out[e.Name] = view.Answer
	return out
}

func (s *Server) applyValidation(view *web.ElementView, e *config.Element, scope eval.Scope) {
	if view.Disabled {
		return
	}
	for _, f := range e.Fields() {
		s.applyConstraint(view, f, scope)
	}
	if view.Invalid {
		return
	}
	if view.Value == "" && (view.Required || !emptyIsAnAnswer(e.Type)) {
		return
	}
	if field, message := s.constraintFailure(view); field != "" {
		view.Invalid = true
		view.Message = message
		if custom, spans := s.prose(e.Messages[field], scope); custom != "" {
			view.MessageProse = spans
			view.Message = custom
		}
		return
	}
	for _, rule := range e.Validate {
		ok, err := s.exprCache().EvalBool(string(rule.Check), scope)
		if err != nil || !ok {
			view.Invalid = true
			view.Message, view.MessageProse = s.prose(rule.Message, scope)
			return
		}
	}
}

func (s *Server) constraintFailure(v *web.ElementView) (string, string) {
	value := v.Value
	if n, ok := atoiOK(v.MinLength); ok && len([]rune(value)) < n {
		return config.FieldMinLength, "Enter at least " + v.MinLength + " characters."
	}
	if n, ok := atoiOK(v.MaxLength); ok && len([]rune(value)) > n {
		return config.FieldMaxLength, "Enter at most " + v.MaxLength + " characters."
	}
	if num, ok := atofOK(value); ok && !math.IsInf(num, 0) && !math.IsNaN(num) {
		if bound, has := atofOK(v.Min); has && num < bound {
			return config.FieldMin, "Enter a value of at least " + v.Min + "."
		}
		if bound, has := atofOK(v.Max); has && num > bound {
			return config.FieldMax, "Enter a value of at most " + v.Max + "."
		}
		if !stepHolds(v, num) {
			return config.FieldStep, "Use increments of " + v.Step + "."
		}
	} else if v.Kind == string(config.ElementNumber) {
		return config.FieldStep, "Enter a number."
	}
	if !s.patternHolds(v.Pattern, value) {
		return config.FieldPattern, "Use the requested format."
	}
	return "", ""
}

// stepHolds checks a number lands on the step grid.
//
// Counted from min where there is one, exactly as HTML does, so step = 2 with
// min = 1 admits 1, 3, 5 rather than the even numbers.
//
// The tolerance is what makes this usable on a float: 0.1 + 0.2 is not 0.3 in
// binary, and a form that rejects a value the browser's own spinner produced is
// worse than one that lets a hair's breadth through.
func stepHolds(v *web.ElementView, num float64) bool {
	step, ok := atofOK(v.Step)
	if !ok || step <= 0 {
		return true
	}
	base, ok := atofOK(v.Min)
	if !ok {
		base = 0
	}

	offset := math.Abs(math.Mod(num-base, step))
	return offset < 1e-9 || math.Abs(offset-step) < 1e-9
}

// patternHolds applies an HTML pattern.
//
// One of the few places a regular expression is right, and it is not klyft's:
// the pattern comes from the config author, who wrote it expecting HTML's
// semantics.
//
// An unparseable one passes and is logged: rejecting every value a person types
// is worse, and load already refuses a literal bad pattern, so reaching here
// means an expression rendered to something regexp cannot read.
func (s *Server) patternHolds(pattern, value string) bool {
	if pattern == "" {
		return true
	}
	re, err := config.CompileHTMLPattern(pattern)
	if err != nil {
		s.log.Warn("validate pattern", "pattern", pattern, "error", err)
		return true
	}
	return re.MatchString(value)
}

func atoiOK(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// atoiOr parses a non-negative int, falling back when there is not one.
func atoiOr(s string, fallback int) int {
	if n, ok := atoiOK(s); ok && n >= 0 {
		return n
	}
	return fallback
}

func atofOK(s string) (float64, bool) {
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// applyConstraint renders one constraint into its HTML attribute.
//
// Values may be expressions, which is what lets a bound be computed from
// another field while still reaching the browser as a real attribute.
func (s *Server) applyConstraint(view *web.ElementView, f config.RuleField, scope eval.Scope) {
	rendered := s.text(f.Value, scope)

	switch f.Name {
	case config.FieldRequired:
		// Not eval.Truthy: the text came from a boolean expression, so "false"
		// means false rather than a non-empty string.
		view.Required = rendered != "" && rendered != "false"
	case config.FieldMin:
		view.Min = rendered
	case config.FieldMax:
		view.Max = rendered
	case config.FieldStep:
		view.Step = rendered
	case config.FieldMinLength:
		view.MinLength = rendered
	case config.FieldMaxLength:
		view.MaxLength = rendered
	case config.FieldPattern:
		view.Pattern = rendered
	}
}

func (s *Server) publishControl(local bindings, e *config.Element, view *web.ElementView) {
	local.set(e.Name, binding{value: view.Answer, unavailable: view.AnswerUnavailable})
	for _, effect := range local.effects {
		replaceDependency(effect.names, e.Name, s.controlReads(e, view, effect.names))
	}
	if local.unidentified != nil {
		replaceDependency(local.unidentified, e.Name, view.SelectedLabelUnavailable() || s.controlReads(e, view, local.unidentified))
	}
}

// Only a live automatic default can change the value. Option expressions
// use the same item scope as selection and review.
func (s *Server) controlReads(e *config.Element, view *web.ElementView, names map[string]bool) bool {
	choices, label := s.optionReads(e, names)
	return choices || label || s.readsAny(e.Visible, names) || s.readsAny(e.Disabled, names) ||
		view.Automatic && s.readsAny(e.Default.Expr, names)
}
