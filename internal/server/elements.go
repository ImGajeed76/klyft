package server

import (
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
func (s *Server) buildElements(
	form *config.Form, values map[string]string, scope eval.Scope, creds map[string]string,
) []web.ElementView {
	if form == nil {
		return nil
	}

	local := make(eval.Scope, len(scope)+len(values))
	for name, v := range scope {
		local[name] = v
	}
	for name, v := range values {
		local[name] = v
	}

	// The visitor's credentials, not none: a form's requests go to the same
	// upstream as everything else, and without them every option list is
	// silently empty.
	exec := s.executorFor(creds)
	out := make([]web.ElementView, 0, len(form.Element))

	for _, ref := range form.Blocks {
		switch ref.Kind {
		case config.BlockRequest:
			if ref.Index < len(form.Request) {
				s.runFormRequest(exec, &form.Request[ref.Index], local)
			}

		case config.BlockElement:
			if ref.Index >= len(form.Element) {
				continue
			}
			e := &form.Element[ref.Index]

			view, visible := s.buildElement(e, values, local)
			if !visible {
				continue
			}
			out = append(out, view)

			// An element contributes its value to what follows, so a later
			// block can depend on it. It reads the scope from before this
			// point, which is what stops a field referencing itself.
			if e.Type.CollectsValue() && e.Name != "" {
				local[e.Name] = valueOrDefault(values[e.Name], view.Value)
			}
		}
	}
	return out
}

// runFormRequest executes one request block inside a form, merging its outputs
// into the scope the blocks below will see.
func (s *Server) runFormRequest(exec *run.Executor, call *config.UseRef, local eval.Scope) {
	target, ok := s.conf().Request[call.Use]
	// Only reads happen while a form is being drawn. A form is re-rendered on
	// every keystroke, so anything with a side effect here would fire dozens of
	// times.
	if !ok || !target.IsSafe() {
		return
	}

	res := exec.Do(s.ctx(), target, call.Input, local)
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

	for name, v := range res.Outputs {
		local[name] = v
	}
}

func valueOrDefault(posted, rendered string) string {
	if posted != "" {
		return posted
	}
	return rendered
}

// buildElement evaluates one control. The second return is whether it renders
// at all.
func (s *Server) buildElement(
	e *config.Element, values map[string]string, scope eval.Scope,
) (web.ElementView, bool) {
	if !e.Visible.IsZero() {
		visible, err := s.exprCache().EvalBool(string(e.Visible), scope)
		if err != nil {
			s.log.Warn("element visible", "element", e.Name, "error", err)
		}
		if !visible {
			return web.ElementView{}, false
		}
	}

	view := web.ElementView{
		Kind:        string(e.Type),
		Name:        e.Name,
		Label:       e.Label,
		Help:        e.Help,
		Placeholder: e.Placeholder,
		Text:        s.text(e.Text, scope),
	}

	if disabled, err := s.exprCache().EvalBool(string(e.Disabled), scope); err == nil {
		view.Disabled = disabled
	}

	// A posted value wins over a default: the default is what to start from,
	// not what to keep reverting to.
	if posted, ok := values[e.Name]; ok {
		view.Value = posted
	} else if !e.Default.IsZero() {
		view.Value = s.text(e.Default, scope)
	}

	if e.Type.HasOptions() {
		view.Options = s.buildOptions(e, view.Value, scope)
	}
	s.applyValidation(&view, e, scope)

	return view, true
}

// buildOptions evaluates an element's choices.
//
// An option is either a plain value, in which case it is both the stored value
// and the visible label, or an object whose fields the config names. klyft does
// not guess which field is which, because it cannot.
func (s *Server) buildOptions(e *config.Element, selected string, scope eval.Scope) []web.OptionView {
	raw, err := s.exprCache().Eval(string(e.Options), scope)
	if err != nil {
		s.log.Warn("element options", "element", e.Name, "error", err)
		return nil
	}

	items, ok := raw.([]any)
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
		opt.Selected = opt.Value == selected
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

		if rule.Check.IsZero() || view.Value == "" {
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

// applyConstraint renders one constraint into its HTML attribute.
//
// Values may be expressions, which is what lets a bound be computed from
// another field while still reaching the browser as a real attribute.
func (s *Server) applyConstraint(view *web.ElementView, f config.RuleField, scope eval.Scope) {
	rendered := s.text(f.Value, scope)

	switch f.Name {
	case config.FieldRequired:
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
