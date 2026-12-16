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

// NamesAValue reports whether this element puts something in scope.
func (e *Element) NamesAValue() bool { return e.Name != "" && e.Type.CollectsValue() }

// CompileHTMLPattern compiles a `pattern` the way a browser applies one.
//
// Anchored at both ends, so it matches the whole value rather than any part of
// it: without that, "my test run" passes a pattern meant to admit "my".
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

// Constraints are the standard checks attached directly to an element.
type Constraints struct {
	Required  Value `toml:"required"`
	Min       Value `toml:"min"`
	Max       Value `toml:"max"`
	Step      Value `toml:"step"`
	MinLength Value `toml:"minlength"`
	MaxLength Value `toml:"maxlength"`
	Pattern   Value `toml:"pattern"`
}

// ValidateRule is a custom expression and its failure message.
type ValidateRule struct {
	// Check is an expression that must evaluate true. It covers what a bound
	// cannot express, such as two fields that have to match.
	Check Expr `toml:"check"`

	// Message is shown when this rule fails.
	Message Value `toml:"message"`
}

// Standard element constraints, as written in config.
const (
	FieldRequired  = "required"
	FieldMin       = "min"
	FieldMax       = "max"
	FieldStep      = "step"
	FieldMinLength = "minlength"
	FieldMaxLength = "maxlength"
	FieldPattern   = "pattern"
)

// Fields gives verification and rendering the same ordered constraints.
func (r Constraints) Fields() []RuleField {
	all := []RuleField{
		{Name: FieldMax, Value: r.Max},
		{Name: FieldMaxLength, Value: r.MaxLength},

		{Name: FieldMin, Value: r.Min},
		{Name: FieldMinLength, Value: r.MinLength},
		{Name: FieldPattern, Value: r.Pattern},
		{Name: FieldRequired, Value: r.Required},
		{Name: FieldStep, Value: r.Step},
	}

	out := make([]RuleField, 0, len(all))
	for _, f := range all {
		if !f.Value.IsZero() {
			out = append(out, f)
		}
	}
	return out
}

// RuleField pairs an element constraint with its declared value.
type RuleField struct {
	Name  string
	Value Value
}

// Element describes a single form or view control.
type Element struct {
	Constraints
	Messages map[string]Value `toml:"messages"`
	Span     int              `toml:"span"`
	URL      bool             `toml:"url"`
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
	// Objects are selected by key. The answer retains the entire item.
	Options        Value `toml:"options"`
	OptionKey      Expr  `toml:"option_key"`
	OptionLabel    Expr  `toml:"option_label"`
	OptionDisabled Expr  `toml:"option_disabled"`

	// Default follows earlier fields until the user edits this answer.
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

// Form is an ordered sequence of elements, computations and requests.
//
// Order is semantic: every block affects only what comes below it. That is what
// makes a select's options depend on a field above it while ruling out the
// reverse, which would be a cycle.
type Form struct {
	Constants  map[string]any `toml:"constants"`
	Compute    []Compute      `toml:"compute"`
	Export     []string       `toml:"export"`
	InputOrder []string       `toml:"-"`
	Inline     bool           `toml:"-"`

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
	// Once routes named outputs directly to the submitting browser, outside
	// the scope of later expressions and persistent metadata.
	Once      map[string]string `toml:"once"`
	OnceOrder []string          `toml:"-"`
	InlineCall
	OnError string   `toml:"on_error"`
	Pass    []string `toml:"pass"`
	// Use is the id of the request or form being called.
	Use string `toml:"use"`

	// Input maps the callee's declared input names to expressions evaluated in
	// the caller's scope.
	Input map[string]Expr `toml:"input"`

	// Disabled skips this call when it evaluates true.
	Disabled Expr `toml:"disabled"`
}
