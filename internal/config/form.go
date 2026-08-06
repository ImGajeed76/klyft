package config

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

// CollectsValue reports whether this element contributes a value to state.
// A label displays and collects nothing.
func (t ElementType) CollectsValue() bool { return t != ElementLabel }

// TakesOptions reports whether this element renders a set of choices.
func (t ElementType) TakesOptions() bool {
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
// Rules are a list rather than a single table so each carries its own message,
// which is what lets "too small" and "too big" say different things.
//
// The first rule in the list is the native one: its constraint-shaped fields
// become real HTML attributes so the browser participates in validation. Later
// rules carry Check only. A constraint-shaped field after the first rule is a
// load error, so the mistake fails loudly instead of being silently dropped by
// the renderer.
//
// Constraint values are Values rather than literals on purpose. That keeps the
// declarative shape the renderer needs while allowing a bound computed from
// other fields, which is how max = "{{ node_max_cores }}" still renders a real
// max attribute.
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

// HasConstraints reports whether this rule carries any constraint-shaped field,
// meaning fields the renderer can lift into HTML attributes.
func (r ValidateRule) HasConstraints() bool {
	return !r.Required.IsZero() || !r.Min.IsZero() || !r.Max.IsZero() ||
		!r.Step.IsZero() || !r.MinLength.IsZero() || !r.MaxLength.IsZero() ||
		!r.Pattern.IsZero()
}

// ConstraintNames returns the constraint-shaped fields this rule sets, sorted,
// so a diagnostic can name exactly what was misplaced.
func (r ValidateRule) ConstraintNames() []string {
	var names []string
	for _, c := range []struct {
		name string
		set  bool
	}{
		{"max", !r.Max.IsZero()},
		{"maxlength", !r.MaxLength.IsZero()},
		{"min", !r.Min.IsZero()},
		{"minlength", !r.MinLength.IsZero()},
		{"pattern", !r.Pattern.IsZero()},
		{"required", !r.Required.IsZero()},
		{"step", !r.Step.IsZero()},
	} {
		if c.set {
			names = append(names, c.name)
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
	Help  string `toml:"help"`

	// Text is the content of a label element.
	Text Value `toml:"text"`

	// Placeholder shows a format example. It is not a substitute for a label.
	Placeholder string `toml:"placeholder"`

	// Options supplies the choices for a select, multiselect, or radio.
	Options Expr `toml:"options"`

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
