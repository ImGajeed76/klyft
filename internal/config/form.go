package config

import (
	"regexp"
	"slices"
)

// ElementType names a kind of form control.
type ElementType string

// The element catalog. Every one maps to a plain HTML control, which is what
// keeps server-side rendering honest: there is no widget here that needs
// JavaScript to exist.
const (
	ElementText        ElementType = "text"
	ElementTextarea    ElementType = "textarea"
	ElementNumber      ElementType = "number"
	ElementSelect      ElementType = "select"
	ElementMultiselect ElementType = "multiselect"
	ElementToggle      ElementType = "toggle"
	ElementRadio       ElementType = "radio"
	ElementSecret      ElementType = "secret"
	ElementLabel       ElementType = "label"
)

// ElementTypes lists every valid element type, for validation and diagnostics.
var ElementTypes = []ElementType{
	ElementText, ElementTextarea, ElementNumber, ElementSelect,
	ElementMultiselect, ElementToggle, ElementRadio, ElementSecret, ElementLabel,
}

// IsValid reports whether t names an element klyft knows how to render.
func (t ElementType) IsValid() bool { return slices.Contains(ElementTypes, t) }

// CollectsValue reports whether this element contributes a value to state.
// A label displays and collects nothing.
func (t ElementType) CollectsValue() bool { return t != ElementLabel }

// NamesAValue reports whether this element puts something in scope. A control
// with no name collects nothing anything else can read.
func (e *Element) NamesAValue() bool { return e.Name != "" && e.Type.CollectsValue() }

// CompileHTMLPattern compiles a `pattern` the way a browser applies one.
//
// Anchored at both ends, so it matches the whole value rather than any part of
// it: without that, "my test run" passes a pattern meant to admit "my". One
// definition, because load compiles a literal pattern to refuse a bad one and
// the server compiles the rendered pattern to apply it, and a wrapping that
// differed would let one through the check and fail at the other.
func CompileHTMLPattern(src string) (*regexp.Regexp, error) {
	return regexp.Compile("^(?:" + src + ")$")
}

// HasOptions reports whether this element renders a set of choices.
//
// Every case is listed rather than falling through to default, so the
// exhaustive linter forces a decision here when a new element type is added.
func (t ElementType) HasOptions() bool {
	switch t {
	case ElementSelect, ElementMultiselect, ElementRadio:
		return true
	case ElementText, ElementTextarea, ElementNumber, ElementToggle, ElementSecret, ElementLabel:
		return false
	default:
		return false
	}
}

// ValidateRule is one validation rule on an element.
//
// Rules are a list so each carries its own message, which is what lets "too
// small" and "too big" say different things. Only the first rule's constraint
// fields become HTML attributes; later rules carry Check only.
type ValidateRule struct {
	Required  Value `toml:"required"`
	Min       Value `toml:"min"`
	Max       Value `toml:"max"`
	Step      Value `toml:"step"`
	MinLength Value `toml:"minlength"`
	MaxLength Value `toml:"maxlength"`
	Pattern   Value `toml:"pattern"`

	// Check is an expression that must evaluate true. It covers what a bound
	// cannot express, such as two fields that have to match.
	Check Expr `toml:"check"`

	// Message is shown when this rule fails.
	Message Value `toml:"message"`
}

// Names of the fields on a validate rule, as written in config.
const (
	FieldRequired  = "required"
	FieldMin       = "min"
	FieldMax       = "max"
	FieldStep      = "step"
	FieldMinLength = "minlength"
	FieldMaxLength = "maxlength"
	FieldPattern   = "pattern"
	FieldCheck     = "check"
	FieldMessage   = "message"
)

// Fields returns every field this rule sets, paired with its value and sorted
// by name.
//
// One list, used for three things: deciding whether a rule carries constraints,
// naming them in a diagnostic, and walking their expressions. An eighth field
// therefore cannot be added to one place and forgotten in another. Sorted so
// diagnostics do not shuffle between runs, which iterating a map would cause.
func (r ValidateRule) Fields() []RuleField {
	all := []RuleField{
		{Name: FieldMax, Value: r.Max, Constraint: true},
		{Name: FieldMaxLength, Value: r.MaxLength, Constraint: true},
		{Name: FieldMessage, Value: r.Message},
		{Name: FieldMin, Value: r.Min, Constraint: true},
		{Name: FieldMinLength, Value: r.MinLength, Constraint: true},
		{Name: FieldPattern, Value: r.Pattern, Constraint: true},
		{Name: FieldRequired, Value: r.Required, Constraint: true},
		{Name: FieldStep, Value: r.Step, Constraint: true},
	}

	out := make([]RuleField, 0, len(all))
	for _, f := range all {
		if !f.Value.IsZero() {
			out = append(out, f)
		}
	}
	return out
}

// RuleField is one field set on a validate rule.
type RuleField struct {
	Name  string
	Value Value
	// Constraint marks a field the renderer can lift into an HTML attribute,
	// as opposed to one that only affects the message.
	Constraint bool
}

// HasConstraints reports whether this rule sets any field the renderer can lift
// into an HTML attribute.
func (r ValidateRule) HasConstraints() bool { return len(r.ConstraintNames()) > 0 }

// ConstraintNames returns the constraint fields this rule sets, sorted.
func (r ValidateRule) ConstraintNames() []string {
	var names []string
	for _, f := range r.Fields() {
		if f.Constraint {
			names = append(names, f.Name)
		}
	}
	return names
}

// Element is one control in a form.
type Element struct {
	// Name is the variable this element writes into state. Labels have none.
	Name string      `toml:"name"`
	Type ElementType `toml:"type"`

	Label string `toml:"label"`

	// Help is the line under the control. A Value, so it can name state: an
	// explanation is often about what has been chosen so far, and "must match
	// {{ name }}" is worth more than a sentence that cannot say which name.
	//
	// Label and Placeholder stay plain. A label that changed as you typed would
	// move the ground under a reader, and a placeholder is a format example
	// rather than a reading of anything.
	Help Value `toml:"help"`

	// Text is the content of a label element.
	Text Value `toml:"text"`

	// Placeholder shows a format example. It is not a substitute for a label.
	Placeholder string `toml:"placeholder"`

	// Options supplies the choices for a select, multiselect, or radio.
	//
	// The expression yields either a list of scalars, where each is both the
	// stored value and the visible label, or a list of objects, in which case
	// OptionValue and OptionLabel name the fields to read.
	Options Expr `toml:"options"`

	// OptionValue and OptionLabel name fields within an option object.
	//
	// These exist because the expression language cannot build a map literal
	// inside a predicate, so `map(xs, {id: .a, label: .b})` is not expressible.
	// Naming the fields is also better than reshaping the data: the renderer
	// learns the shape declaratively instead of having to trust a projection.
	OptionValue string `toml:"option_value"`
	OptionLabel string `toml:"option_label"`

	// Default is the initial value.
	Default Value `toml:"default"`

	// Visible and Disabled are ordinary expressions the config author writes.
	//
	// Nothing here is implicit. A select whose options resolve to nothing
	// renders empty unless the config says otherwise, because a rule a reader
	// cannot see in the file is a rule they cannot reason about.
	Visible  Expr `toml:"visible"`
	Disabled Expr `toml:"disabled"`

	Validate []ValidateRule `toml:"validate"`
}

// Form is an ordered sequence of elements and requests, interleaved.
//
// Order is semantic: every block affects only what comes below it. That is what
// makes a select's options depend on a field above it while ruling out the
// reverse, which would be a cycle.
type Form struct {
	ID   string `toml:"-"`
	File string `toml:"-"`

	// Input declares what this form needs from the klyft that uses it.
	Input map[string]InputDecl `toml:"input"`

	Element []Element `toml:"element"`
	Request []UseRef  `toml:"request"`

	// Output maps names handed back to the klyft to expressions over local
	// scope. Everything not named here stays local and is discarded.
	Output map[string]Expr `toml:"output"`

	// Blocks is the document order of Element and Request entries, recovered at
	// load because a TOML decoder loses the interleaving.
	Blocks []BlockRef `toml:"-"`
}

// UseRef is a call site: it names a unit and wires that unit's declared inputs
// from expressions in the caller's scope.
//
// Wiring is explicit rather than passing whole scopes, which is what keeps a
// request reusable. A request never has to know what its callers call things.
type UseRef struct {
	// Use is the id of the request or form being called.
	Use string `toml:"use"`

	// Input maps the callee's declared input names to expressions evaluated in
	// the caller's scope.
	Input map[string]Expr `toml:"input"`

	// Disabled skips this call when it evaluates true.
	Disabled Expr `toml:"disabled"`
}
