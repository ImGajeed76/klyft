package config

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/ImGajeed76/klyft/internal/icons"
)

// checkRequest validates one request file.
//
// A request's scope is just its declared inputs, plus builtins that are only
// available in specific places: response after the call has been made, poll
// inside the poll conditions.
func (v *validator) checkRequest(r *Request) {
	file := r.File
	scope := NewScope()

	v.checkInputDecls(file, r.Input, scope, BuiltinCredential)

	if r.Send.Path.IsZero() {
		v.diags.Errorf(file, 0, "request has no path")
	}

	v.checkPathAuthority(r)
	v.checkPathResolves(r)

	// The wire block sees the inputs and nothing else: it runs before any
	// response exists.
	v.checkExprInScope(file, "path", r.Send.Path, scope, BuiltinCredential)
	v.checkValueMap(file, "header", r.Send.Header, scope, BuiltinCredential)
	v.checkValueMap(file, "query", r.Send.Query, scope, BuiltinCredential)
	v.checkValueMap(file, "body", r.Send.Body, scope, BuiltinCredential)
	// Not the credential: disabled and success are evaluated over the request's
	// own inputs, which the executor builds with the credential left out, so a
	// name allowed here would be missing there.
	v.checkExprInScope(file, "disabled", r.Disabled, scope)

	// success and output run after the call, so they may read the response.
	v.checkExprInScope(file, "success", r.Send.Success, scope, BuiltinResponse)
	for _, name := range sortedMapKeys(r.Output) {
		v.checkExprInScope(file, fmt.Sprintf("output %q", name), r.Output[name], scope, BuiltinResponse)
	}

	v.checkMeta(r, scope)

	if r.Send.Poll != nil {
		v.checkPoll(r, scope)
	}
}

// checkMeta scope-checks meta the same way as an output, against the request's
// inputs and its response. A credential is rejected outright.
func (v *validator) checkMeta(r *Request, scope *Scope) {
	for _, name := range r.MetaOrder {
		expr, ok := r.Meta[name]
		if !ok {
			continue
		}
		where := fmt.Sprintf("meta %q", name)

		t := v.exprOf(r.File, where, Value{Expr: expr})
		if t == nil {
			continue
		}
		if slices.Contains(t.Deps(), BuiltinCredential) {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     r.File,
				Summary:  where + " reads a credential",
				Detail: "Meta is shown in the run panel, sent in the run JSON and kept in the\n" +
					"browser's storage. A credential named here would outlive the run.",
				Hint: "Describe what the request did, not what it authenticated with.",
			})
			continue
		}
		v.checkScope(r.File, where, t, scope, BuiltinResponse)
	}
}

// checkPathResolves refuses a relative path with nothing to resolve against.
//
// Otherwise the request builds fine and fails on the first click, which is the
// shape of error klyft exists to catch earlier. A path starting with an
// expression, or carrying a scheme anywhere, is left alone: it might render its
// own host.
func (v *validator) checkPathResolves(r *Request) {
	path := strings.TrimSpace(string(r.Send.Path))
	if v.cfg.Global.API.BaseURL != "" || path == "" {
		return
	}
	if pathMayBeAbsolute(path) {
		return
	}

	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     r.File,
		Summary:  fmt.Sprintf("path %q is relative and there is no base_url", path),
		Detail:   "A relative path has nothing to resolve against, so this request\ncannot be sent.",
		Hint:     "Set base_url in " + GlobalFile + ", or write the full URL into the path.",
	})
}

// pathMayBeAbsolute reports whether a path could resolve on its own.
//
// A "://" further along is somebody else's URL being carried as a parameter, so
// only one in the scheme position counts. Separate from authorityIsDynamic
// below, which asks the different question of whether an expression lands in
// the host.
func pathMayBeAbsolute(path string) bool {
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, exprOpen) {
		return true
	}
	scheme := strings.Index(path, "://")
	return scheme >= 0 && !strings.ContainsAny(path[:scheme], "/?#")
}

// checkPathAuthority looks at whether an expression decides which host is
// called, rather than only which resource.
//
// A dynamic host plus a named credential lets a run-time value pick where the
// token goes. See Send.Credential for the rule that names it opts out of.
func (v *validator) checkPathAuthority(r *Request) {
	if !authorityIsDynamic(string(r.Send.Path)) {
		return
	}

	// len, not nil: `credential = []` decodes to an empty slice and means send
	// nothing, so it has no token to put anywhere.
	if len(r.Send.Credential) > 0 {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     r.File,
			Summary:  "path chooses its host with an expression, and the request names credentials",
			Detail: "Naming credentials sends them whatever host the path resolves to, and\n" +
				"an expression means that host is decided when the request runs.",
			Hint: "Write the host into the path, or drop the credential list and let the base URL rule apply.",
		})
		return
	}

	v.diags.Add(Diagnostic{
		Severity: SeverityWarning,
		File:     r.File,
		Summary:  "path chooses its host with an expression",
		Detail: "Whatever the expression resolves to is what klyft connects to, which\n" +
			"is worth being sure of when the value comes from a form or a response.",
		Hint: "If the host is fixed, write it into the path.",
	})
}

// authorityIsDynamic reports whether an expression lands in the authority:
// everything between "://" and the next / ? or #, userinfo and port included.
// A relative path has none.
func authorityIsDynamic(path string) bool {
	open := strings.Index(path, exprOpen)
	if open < 0 {
		return false
	}

	scheme := strings.Index(path, "://")
	if scheme < 0 || scheme > open {
		// No "://" before it means the expression could render the scheme and
		// host itself.
		return strings.HasPrefix(strings.TrimSpace(path), exprOpen)
	}

	rest := path[scheme+len("://"):]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	return strings.Contains(rest[:end], exprOpen)
}

// checkPoll validates the block that makes a request async.
func (v *validator) checkPoll(r *Request, scope *Scope) {
	file := r.File
	p := r.Send.Poll

	target, ok := v.cfg.Request[p.Use]
	switch {
	case p.Use == "":
		v.diags.Errorf(file, 0, "poll block names no request to poll with")
	case !ok:
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("poll uses request %q, which does not exist", p.Use),
			Hint:     hintNearest(p.Use, sortedRequestIDs(v.cfg)),
		})
	case p.Use == r.ID:
		v.diags.Errorf(file, 0, "poll uses this same request, which would never terminate")
	case !target.IsSafe():
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("poll uses request %q, which is not a read", p.Use),
			Detail: "Polling asks whether an operation has finished, over and over.\n" +
				"A request that changes something would do it on every attempt,\n" +
				"and it rides through the checks that keep writes out of a view\n" +
				"and out of a form redrawn on every keystroke.",
			Hint: "Point use at the request that reports the status.",
		})
	}

	if p.Until.IsZero() {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  "poll block has no until condition",
			Detail:   "Without one klyft cannot know when the operation has finished,\nand would poll until the timeout every time.",
		})
	}

	// Poll wiring runs after the first call, so it may read that response.
	v.checkUseInputs(file, "poll", target, p.Input, scope, BuiltinResponse)

	// The conditions read the poll result, not the original response.
	v.checkExprInScope(file, "poll until", p.Until, scope, BuiltinPoll, BuiltinResponse)
	v.checkExprInScope(file, "poll success", p.Success, scope, BuiltinPoll, BuiltinResponse)
	v.checkExprInScope(file, "poll error", p.Error, scope, BuiltinPoll, BuiltinResponse)
}

// checkInputDecls validates an [input] block, declaring each name as it goes.
//
// Sorted and incremental, because that is the order the value is resolved in:
// a default may read a sibling declared before it and not one after.
//
// A form's answers to its own inputs are evaluated against the step's wiring,
// where no credential is in scope, so the caller says whether one may be read.
func (v *validator) checkInputDecls(
	file string, in map[string]InputDecl, scope *Scope, builtins ...string,
) {
	for _, name := range sortedMapKeys(in) {
		decl := in[name]

		if decl.Env != "" && !decl.Value.IsZero() {
			v.diags.Errorf(file, 0, "input %q sets both env and value", name)
		}
		for _, part := range []struct {
			what string
			val  Value
		}{{"default", decl.Default}, {"value", decl.Value}} {
			where := fmt.Sprintf("input %q %s", name, part.what)
			if t := v.exprOf(file, where, part.val); t != nil {
				v.checkScope(file, where, t, scope, builtins...)
			}
		}
		scope.Declare(name, fromInput)
	}
}

// checkForm validates a form and returns the names it exports.
func (v *validator) checkForm(f *Form) {
	file := f.File
	scope := NewScope()

	// Everything the step has to wire, declared before any of the form's own
	// answers are checked. That is the order stepScope resolves them in: all the
	// wiring first, then the form's answers over the top. So a default may read a
	// wired sibling whatever order the two sort in, and only a sibling the form
	// answers itself has to come first.
	for _, name := range sortedMapKeys(f.Input) {
		if decl := f.Input[name]; decl.Default.IsZero() && decl.Value.IsZero() && decl.Env == "" {
			scope.Declare(name, fromInput)
		}
	}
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

	if e.Type.CollectsValue() && e.Name != "" {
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
		// A default, a fixed value or an environment variable is the form
		// answering its own question, so the step has nothing to supply.
		if !decl.Default.IsZero() || !decl.Value.IsZero() || decl.Env != "" {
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

	// One without the other silently falls back to using the whole option as
	// both, which is never what someone setting a single field meant.
	if (e.OptionValue == "") != (e.OptionLabel == "") {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  where + " sets only one of option_value and option_label",
			Detail:   "Set both when options are objects, or neither when they are plain values.",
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
		// mistake invisible, so it is caught here instead. Anchored the same way
		// the server anchors it, or a pattern that only breaks once wrapped would
		// still get through.
		if src, ok := rule.Pattern.Literal.(string); ok && src != "" {
			if _, err := regexp.Compile("^(?:" + src + ")$"); err != nil {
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

// checkKlyft validates a klyft: steps and requests interleaved, then submit.
func (v *validator) checkKlyft(k *Klyft) {
	file := k.File
	scope := NewScope()

	for _, ref := range k.Blocks {
		switch ref.Kind {
		case BlockRequest:
			if ref.Index < len(k.Request) {
				v.checkKlyftRequest(k, &k.Request[ref.Index], scope)
			}
		case BlockStep:
			if ref.Index < len(k.Step) {
				v.checkStep(file, &k.Step[ref.Index], scope)
			}
		}
	}

	if len(k.Step) == 0 && len(k.Submit) == 0 {
		v.diags.Errorf(file, 0, "klyft has neither steps nor submit, so it does nothing")
	}

	// Submit runs after every step, so it sees the final scope.
	for i := range k.Submit {
		v.checkUseRef(file, fmt.Sprintf("submit %d", i+1), &k.Submit[i], scope)
	}
}

// checkKlyftRequest validates a request block between a klyft's steps.
//
// The block runs while a step is drawn, and a step is drawn again on every
// keystroke, so klyft only runs a read there. A write is therefore not a risky
// thing that happens, it is a thing that never happens, and its outputs stay
// unset for everything below.
func (v *validator) checkKlyftRequest(k *Klyft, ref *UseRef, scope *Scope) {
	v.checkUseRef(k.File, "request", ref, scope)

	v.checkRedrawnRequestIsRead(k.File, "a klyft never runs between its steps", ref)
}

// checkRedrawnRequestIsRead refuses a write in a chain that runs while a page is
// being drawn.
//
// A form is redrawn on every keystroke and a klyft's steps redraw with it, so
// klyft runs only a read in either. A write there is not a risky thing that
// happens, it is a thing that never happens, and its outputs stay unset for
// everything below.
func (v *validator) checkRedrawnRequestIsRead(file, where string, ref *UseRef) {
	target, ok := v.cfg.Request[ref.Use]
	if !ok || target.IsSafe() {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary: fmt.Sprintf("request %q is a %s, which %s",
			ref.Use, target.MethodOrDefault(), where),
		Detail: "It redraws as someone types, so only reads happen there.\n" +
			"This block would be skipped every time, and anything it declares\nwould stay unset.",
		Hint: "Move it to [[submit]], which is where a klyft writes.",
	})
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
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s uses form %q, which does not exist", where, s.Form),
			Hint:     hintNearest(s.Form, sortedFormIDs(v.cfg)),
		})
		return
	}

	v.checkExprInScope(file, where+" disabled", s.Disabled, scope)
	v.checkDeclaredInputs(file, where, formInputNames(form), s.Input, scope, form.File)
	v.checkStepWiresEverything(file, where, form, s)

	for _, name := range sortedMapKeys(form.Output) {
		scope.Declare(name, fromStep+" "+s.Form)
	}
}

// checkView validates a view: requests and widgets interleaved.
func (v *validator) checkView(view *View) {
	scope := NewScope()
	for _, ref := range view.Blocks {
		switch ref.Kind {
		case BlockRequest:
			if ref.Index < len(view.Request) {
				v.checkViewRequest(view, &view.Request[ref.Index], scope)
			}
		case BlockWidget:
			if ref.Index < len(view.Widget) {
				v.checkWidget(view, &view.Widget[ref.Index], scope)
			}
		}
	}
}

// checkViewRequest validates a request that runs automatically on view load.
//
// Nothing is forbidden here: the config author is trusted, and a GET can leak
// as thoroughly as a DELETE destroys. But a mutating request wired to fire on
// page load is legal and almost always a mistake, so it warns.
func (v *validator) checkViewRequest(view *View, ref *UseRef, scope *Scope) {
	v.checkUseRef(view.File, "request", ref, scope)

	target, ok := v.cfg.Request[ref.Use]
	if !ok || target.IsSafe() {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityWarning,
		File:     view.File,
		Summary: fmt.Sprintf("request %q is a %s and runs automatically when this view loads",
			ref.Use, target.MethodOrDefault()),
		Detail: "Opening the page, refreshing it, or a browser restoring the tab\nwould all fire it.",
		Hint:   "If that is deliberate, ignore this. Otherwise move it behind a button.",
	})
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

	v.checkExprInScope(file, where+" value", w.Value, scope)
	v.checkExprInScope(file, where+" visible", w.Visible, scope)
	v.checkExprInScope(file, where+" disabled", w.Disabled, scope)
	v.checkExprInScope(file, where+" source", w.Source, scope)
	if t := v.exprOf(file, where+" empty", w.Empty); t != nil {
		v.checkScope(file, where+" empty", t, scope)
	}
	v.checkPlainText(file, where, map[string]string{fieldLabel: w.Label})

	if w.Type == WidgetTable && w.Source.IsZero() {
		v.diags.Errorf(file, 0, "%s is a table but has no source to iterate", where)
	}
	if w.Type == WidgetButton {
		v.checkAction(file, where, w.Label, w.Action, scope)
	} else if w.IsSet() {
		v.diags.Add(notAButton(file, where))
	}

	// A column reads the current row rather than the view's scope, so row
	// fields and the row builtins are what is available inside one.
	for i := range w.Column {
		v.checkColumn(file, fmt.Sprintf("%s column %d", where, i+1), &w.Column[i])
	}
	if len(w.Column) > 0 && w.Type != WidgetTable {
		v.diags.Errorf(file, 0, "%s has columns but is not a table", where)
	}
}

// checkColumn validates one table column.
//
// Names are deliberately not checked here, which is why no scope is passed.
// Column expressions read the fields of a row, and klyft cannot know what
// fields a row has without running the request that produced it. That is also
// what keeps a request like reboot-guest usable from a form and a table row
// alike. Syntax is still checked.
func (v *validator) checkColumn(file, where string, c *Column) {
	if c.Type != "" && !c.Type.IsValid() {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s has unknown type %q", where, c.Type),
			Hint:     hintNearest(string(c.Type), widgetTypeNames()),
		})
	}

	v.exprOnly(file, where+" value", c.Value)
	v.exprOnly(file, where+" visible", c.Visible)
	v.exprOnly(file, where+" disabled", c.Disabled)
	v.checkPlainText(file, where, map[string]string{fieldLabel: c.Label})

	switch {
	case c.Type == WidgetButton:
		v.checkActionShape(file, where, c.Label, c.Action)
		v.checkKlyftPrefill(file, where, c.Action, nil)
	case c.IsSet():
		v.diags.Add(notAButton(file, where))
	}

	if c.IsSet() {
		// Compiled but not scope-checked, like everything else in a column: the
		// row's fields are unknowable here. A confirm that fails to compile
		// renders empty, and an empty confirm is a destructive button with
		// nothing in front of it.
		v.exprOf(file, where+" confirm", c.Confirm)
		for _, name := range sortedMapKeys(c.Input) {
			v.exprOnly(file, fmt.Sprintf("%s input %q", where, name), c.Input[name])
		}
	}
}

// notAButton reports wiring that is checked and then never drawn, because only
// a button acts on it.
func notAButton(file, where string) Diagnostic {
	return Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  where + " names a request or a klyft but is not a button",
		Detail:   "Only a button fires one. Anything else renders as text.",
		Hint:     "Set type = \"button\", or drop the request and klyft keys.",
	}
}

// checkAction validates a button's destination and wiring.
func (v *validator) checkAction(file, where, label string, a Action, scope *Scope) {
	if !v.checkActionShape(file, where, label, a) {
		return
	}

	if target, ok := v.cfg.Request[a.Request]; ok {
		v.checkDeclaredInputs(file, where, requestInputNames(target), a.Input, scope, target.File)
	}
	v.checkKlyftPrefill(file, where, a, scope)

	// No row here. A widget is not drawn per row, so a confirm reading one
	// renders empty, and an empty confirm is a button that asks nothing: the
	// config says a question is put to someone and none is. Only a column's
	// confirm may read a row, and that one is checked where columns are.
	if t := v.exprOf(file, where+" confirm", a.Confirm); t != nil {
		v.checkScope(file, where+" confirm", t, scope)
	}
}

// checkKlyftPrefill checks what a button opening a klyft hands it.
//
// A klyft declares no inputs, so these are not wiring in the usual sense: they
// arrive as the first step's answers, and the names have to be that form's
// controls. Nothing prefills a name that matches none, so it is the shape klyft
// refuses everywhere else, a config saying something that never happens.
func (v *validator) checkKlyftPrefill(file, where string, a Action, scope *Scope) {
	target, ok := v.cfg.Klyft[a.Klyft]
	if !ok || len(target.Step) == 0 {
		return
	}
	form, ok := v.cfg.Form[target.Step[0].Form]
	if !ok {
		return
	}

	controls := make(map[string]bool, len(form.Element))
	for i := range form.Element {
		if e := &form.Element[i]; e.Name != "" && e.Type.CollectsValue() {
			controls[e.Name] = true
		}
	}

	for _, name := range sortedMapKeys(a.Input) {
		if !controls[name] {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary: fmt.Sprintf("%s prefills %q, which is not a control on the first step of %q",
					where, name, a.Klyft),
				Detail: fmt.Sprintf("Opening a klyft fills in its first step, so these are the\n"+
					"element names in %s.", form.File),
				Hint: hintNearest(name, sortedMapKeys(controls)),
			})
			continue
		}
		if scope != nil {
			v.checkExprInScope(file, fmt.Sprintf("%s input %q", where, name), a.Input[name], scope)
		}
	}
}

// checkActionShape validates a button's destination and how it is drawn, and
// reports whether it names one at all.
//
// Everything here is independent of scope, which is what lets a column share it:
// a column's expressions read a row klyft cannot know, so they are compiled and
// no more.
func (v *validator) checkActionShape(file, where, label string, a Action) bool {
	if !a.IsSet() {
		v.diags.Errorf(file, 0, "%s is a button but names neither a request nor a klyft", where)
		return false
	}
	v.checkActionTargets(file, where, a)
	v.checkDestructiveHasConfirm(file, where, a)
	v.checkActionLook(file, where, label, a)
	return true
}

// checkDestructiveHasConfirm refuses an irreversible action with nothing asked
// before it.
//
// Caught at load rather than left to the author's judgment, because this is the
// one mistake in a config that cannot be undone by fixing the config. A button
// marked destructive is one klyft has been told will destroy something, and a
// row of them a mouse-width apart is a misclick away from the wrong guest.
func (v *validator) checkDestructiveHasConfirm(file, where string, a Action) {
	if !a.IsDestructive() || !a.Confirm.IsZero() {
		return
	}
	v.diags.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Summary:  where + " is destructive but asks nothing first",
		Detail:   "A destructive action cannot be undone by editing the config afterwards.",
		Hint:     `Add a confirm, such as confirm = "Delete {{ name }}?"`,
	})
}

// checkActionLook validates how a button is drawn.
//
// An unknown style would render as an unstyled button, which looks like a
// styling bug rather than a typo. An unknown icon is a warning rather than an
// error, matching sidebar entries: the button still works, it just draws a
// fallback nobody asked for.
func (v *validator) checkActionLook(file, where, label string, a Action) {
	if a.Style != "" && !slices.Contains(ButtonStyles, a.Style) {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("%s has unknown style %q", where, a.Style),
			Detail:   "Known styles: " + strings.Join(ButtonStyles, ", "),
			Hint:     hintNearest(a.Style, ButtonStyles),
		})
	}
	// An icon is not a name. A button whose only content is a decorative glyph
	// is announced as "button" and nothing else, and klyft cannot invent the
	// word because it does not know what the request does.
	if label == "" {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  where + " has no label",
			Detail:   "A button's label is its text and its accessible name.",
			Hint:     "Say what it does: label = \"Reboot\".",
		})
	}
	if a.Icon != "" && !icons.Has(a.Icon) {
		v.diags.Add(Diagnostic{
			Severity: SeverityWarning,
			File:     file,
			Summary:  fmt.Sprintf("%s uses icon %q, which does not exist", where, a.Icon),
			Detail:   fmt.Sprintf("klyft ships %d Lucide icons; unknown names fall back to a box.", icons.Count()),
			Hint:     hintNearest(a.Icon, icons.Names()),
		})
	}
}

// checkActionTargets makes sure a button points at exactly one real thing.
func (v *validator) checkActionTargets(file, where string, a Action) {
	if a.Request != "" && a.Klyft != "" {
		v.diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  where + " names both a request and a klyft",
			Detail:   "A button does one or the other.",
		})
		return
	}

	if a.Request != "" {
		if _, ok := v.cfg.Request[a.Request]; !ok {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("%s uses request %q, which does not exist", where, a.Request),
				Hint:     hintNearest(a.Request, sortedRequestIDs(v.cfg)),
			})
		}
	}
	if a.Klyft != "" {
		if _, ok := v.cfg.Klyft[a.Klyft]; !ok {
			v.diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     file,
				Summary:  fmt.Sprintf("%s opens klyft %q, which does not exist", where, a.Klyft),
				Hint:     hintNearest(a.Klyft, sortedKlyftIDs(v.cfg)),
			})
		}
	}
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
func joinWidgetTypes() string  { return strings.Join(widgetTypeNames(), ", ") }

func elementTypeNames() []string {
	out := make([]string, 0, len(ElementTypes))
	for _, t := range ElementTypes {
		out = append(out, string(t))
	}
	sort.Strings(out)
	return out
}

func widgetTypeNames() []string {
	out := make([]string, 0, len(WidgetTypes))
	for _, t := range WidgetTypes {
		out = append(out, string(t))
	}
	sort.Strings(out)
	return out
}

func formInputNames(f *Form) map[string]InputDecl       { return f.Input }
func requestInputNames(r *Request) map[string]InputDecl { return r.Input }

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
