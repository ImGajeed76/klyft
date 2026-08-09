package server

import (
	"context"
	"maps"
	"math"
	"slices"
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
// It also returns the form's scope after every block, which is what [output]
// is evaluated over.
func (s *Server) buildElements(
	ctx context.Context,
	form *config.Form, values formValues, prefix string, scope eval.Scope, creds map[string]string,
) ([]web.ElementView, eval.Scope) {
	if form == nil {
		return nil, nil
	}

	// Only what the step wired: a value another step posted must not stand in
	// for it.
	local := make(eval.Scope, len(scope)+len(form.Element))
	maps.Copy(local, scope)

	// The visitor's credentials, not none: a form's requests go to the same
	// upstream as everything else, and without them every option list is
	// silently empty.
	exec := s.executorFor(creds)
	out := make([]web.ElementView, 0, len(form.Element))

	for _, ref := range form.Blocks {
		switch ref.Kind {
		case config.BlockRequest:
			if ref.Index < len(form.Request) {
				s.runFormRequest(ctx, exec, &form.Request[ref.Index], local)
			}

		case config.BlockElement:
			if ref.Index >= len(form.Element) {
				continue
			}
			e := &form.Element[ref.Index]

			view, visible := s.buildElement(e, values, prefix, local)
			if !visible {
				continue
			}
			out = append(out, view)

			// An element contributes its value to what follows, so a later
			// block can depend on it, and reads the scope from before this
			// point.
			if e.NamesAValue() {
				local[e.Name] = elementValue(e.Type, view.Values, view.Value)
			}
		}
	}
	return out, local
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
	case config.ElementToggle:
		return toggleOn(single)
	default:
		return single
	}
}

// runFormRequest executes one request block inside a form, merging its outputs
// into the scope the blocks below will see.
//
// ctx must be the visitor's: a form redraws on every keystroke, so a call on a
// background context outlives the render that wanted it and runs to its full
// send timeout with nobody waiting.
func (s *Server) runFormRequest(
	ctx context.Context, exec *run.Executor, call *config.UseRef, local eval.Scope,
) {
	res := s.runReadBlock(ctx, exec, call, local)
	if res == nil {
		return
	}
	switch res.Outcome {
	case run.OutcomeOK:
		// Nothing to say.
	case run.OutcomeSkipped:
		// Ordinary: something it needs has not been chosen yet.
	default:
		// Not fatal, the elements below simply render with nothing. But
		// swallowing it is how a permanently empty dropdown becomes
		// unexplainable.
		s.log.Warn("form request",
			"request", call.Use,
			"outcome", string(res.Outcome), "message", res.Message)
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

// buildElement evaluates one control. The second return is whether it renders
// at all.
func (s *Server) buildElement(
	e *config.Element, values formValues, prefix string, scope eval.Scope,
) (web.ElementView, bool) {
	if !s.elementVisible(e, scope) {
		return web.ElementView{}, false
	}

	view := web.ElementView{
		Kind:        string(e.Type),
		Name:        e.Name,
		Field:       fieldName(prefix, e.Name),
		Label:       e.Label,
		Help:        s.text(e.Help, scope),
		Placeholder: e.Placeholder,
		Text:        s.text(e.Text, scope),
	}

	view.Disabled = s.off(e.Disabled, scope, "element disabled", e.Name)

	// A posted value wins over a default: the default is what to start from,
	// not what to keep reverting to.
	view.Values = values.All(view.Field)
	switch {
	case values.Has(view.Field):
		view.Value = values.One(view.Field)
	case !e.Default.IsZero():
		view.Value = s.text(e.Default, scope)
	}

	view.Checked = e.Type == config.ElementToggle && toggleOn(view.Value)
	view.Collects = e.Type.CollectsValue()

	if e.Type.HasOptions() {
		selected := view.Values
		if len(selected) == 0 && view.Value != "" {
			selected = []string{view.Value}
		}
		view.Options = s.buildOptions(e, selected, scope)
	}
	s.applyValidation(&view, e, withOwnValue(scope, e, &view))

	return view, true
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
	out[e.Name] = elementValue(e.Type, view.Values, view.Value)
	return out
}

// buildOptions evaluates an element's choices.
//
// An option is either a plain value, in which case it is both the stored value
// and the visible label, or an object whose fields the config names. klyft does
// not guess which field is which, because it cannot.
func (s *Server) buildOptions(e *config.Element, selected []string, scope eval.Scope) []web.OptionView {
	raw, err := s.exprCache().Eval(string(e.Options), scope)
	if err != nil {
		s.log.Warn("element options", "element", e.Name, "error", err)
		return nil
	}

	items, ok := eval.List(raw)
	if !ok {
		return nil
	}

	out := make([]web.OptionView, 0, len(items))
	for _, item := range items {
		opt := web.OptionView{}

		fields, isObject := item.(map[string]any)
		switch {
		case isObject && e.OptionValue != "":
			opt.Value = eval.Stringify(fields[e.OptionValue])
			opt.Label = eval.Stringify(fields[e.OptionLabel])
		case isObject:
			// An object with no field names declared has nothing klyft can
			// sensibly show, so it is skipped rather than rendered as a Go map.
			continue
		default:
			opt.Value = eval.Stringify(item)
			opt.Label = opt.Value
		}

		if opt.Label == "" {
			opt.Label = opt.Value
		}
		opt.Selected = slices.Contains(selected, opt.Value)
		out = append(out, opt)
	}
	return out
}

// applyValidation lifts the first rule's constraints into HTML attributes and
// evaluates the rest server-side.
//
// Only the first rule's constraints become attributes, because only one set can
// be. Later rules carry checks, which the server owns.
func (s *Server) applyValidation(view *web.ElementView, e *config.Element, scope eval.Scope) {
	for i := range e.Validate {
		rule := &e.Validate[i]

		if i == 0 {
			for _, f := range rule.Fields() {
				if !f.Constraint {
					continue
				}
				s.applyConstraint(view, f, scope)
			}
		}

		// An empty box is a field nobody has reached yet, and complaining about
		// it before they get there is noise; `required` is what says it must be
		// filled. A toggle and a multiselect are different: off and none are
		// answers, so a check on them has to run.
		if view.Value == "" && !emptyIsAnAnswer(e.Type) {
			continue
		}

		// Length, bounds, step and pattern are checked here, not just rendered:
		// a browser check is a convenience, and anything can post this form.
		if i == 0 && !s.constraintsHold(view) {
			view.Invalid = true
			view.Message = s.text(rule.Message, scope)
			return
		}

		if rule.Check.IsZero() {
			continue
		}
		ok, err := s.exprCache().EvalBool(string(rule.Check), scope)
		if err != nil {
			s.log.Warn("element check", "element", e.Name, "error", err)
			continue
		}
		if !ok {
			view.Invalid = true
			view.Message = s.text(rule.Message, scope)
			return
		}
	}
}

// constraintsHold checks a value against the constraints already resolved onto
// the view.
//
// Mirrors HTML: runes for length, numeric bounds, a step counted from min, and
// a pattern matched against the whole value.
func (s *Server) constraintsHold(v *web.ElementView) bool {
	value := v.Value

	if n, ok := atoiOK(v.MinLength); ok && len([]rune(value)) < n {
		return false
	}
	if n, ok := atoiOK(v.MaxLength); ok && len([]rune(value)) > n {
		return false
	}

	if num, err := strconv.ParseFloat(value, 64); err == nil {
		if bound, ok := atofOK(v.Min); ok && num < bound {
			return false
		}
		if bound, ok := atofOK(v.Max); ok && num > bound {
			return false
		}
		if !stepHolds(v, num) {
			return false
		}
	}

	return s.patternHolds(v.Pattern, value)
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
