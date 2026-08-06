package config

// WidgetType names a kind of view widget.
type WidgetType string

// The widget catalog. Deliberately small: each one binds to a value or a list
// and renders it, so none of them assumes anything about the shape an arbitrary
// API returns. A graph would, which is why there is not one.
const (
	WidgetStat   WidgetType = "stat"
	WidgetTable  WidgetType = "table"
	WidgetText   WidgetType = "text"
	WidgetBadge  WidgetType = "badge"
	WidgetButton WidgetType = "button"
)

// WidgetTypes lists every valid widget type, for validation and diagnostics.
var WidgetTypes = []WidgetType{
	WidgetStat, WidgetTable, WidgetText, WidgetBadge, WidgetButton,
}

// IsValid reports whether t names a widget klyft knows how to render.
func (t WidgetType) IsValid() bool {
	for _, known := range WidgetTypes {
		if t == known {
			return true
		}
	}
	return false
}

// Action is what a button does: fire one request, or open one klyft.
//
// Anything needing several steps is a klyft, which is what stops views becoming
// a second orchestration engine.
type Action struct {
	Request string          `toml:"request"`
	Klyft   string          `toml:"klyft"`
	Input   map[string]Expr `toml:"input"`

	// Confirm is the question asked before the action fires. A mutating button
	// without one is a misclick away from damage.
	Confirm Value `toml:"confirm"`
}

// IsSet reports whether this action names a destination.
func (a Action) IsSet() bool { return a.Request != "" || a.Klyft != "" }

// Column is one column of a table widget.
//
// A column binding to a list is data binding, not layout, which is why the
// table widget is allowed to have children while nothing else is.
type Column struct {
	Label string     `toml:"label"`
	Type  WidgetType `toml:"type"`

	// Value is evaluated per row, with the row's fields in scope.
	Value Expr `toml:"value"`

	// Mono sets the column in tabular monospace, for values people compare
	// character by character: ids, hostnames, hashes.
	//
	// Declared rather than guessed. klyft cannot tell an identifier from a word
	// by looking at it, and a heuristic that sets one column monospace and the
	// next proportional looks like a bug even when both are identifiers.
	Mono bool `toml:"mono"`

	// Action makes this column a button. A column renders as a badge by setting
	// Type, not by a separate flag, so there is one spelling per decision.
	Action

	Visible  Expr `toml:"visible"`
	Disabled Expr `toml:"disabled"`
}

// Widget is one thing displayed on a view.
type Widget struct {
	Type WidgetType `toml:"type"`

	// Span is how many of the twelve columns the widget takes, 1 to 12.
	// Widgets flow in document order and wrap when a row fills, which is the
	// same rule the rest of klyft follows: a block affects what comes after it.
	//
	// Defaults to the full width. A widget that says nothing about its size
	// getting a whole row is the readable outcome; a sliver is not.
	Span int `toml:"span"`

	// MaxHeight caps the widget and makes it scroll inside past that, as a CSS
	// length. Omitted, the widget is as tall as its content and the page
	// scrolls, which hides nothing.
	MaxHeight string `toml:"max_height"`

	Label string `toml:"label"`

	// Value is what a stat, text, or badge displays.
	Value Expr `toml:"value"`

	// Source is the list a table iterates.
	Source Expr `toml:"source"`

	Column []Column `toml:"column"`

	// Action makes this widget a button.
	Action

	Visible  Expr `toml:"visible"`
	Disabled Expr `toml:"disabled"`

	// Empty is shown in place of the widget when its data is missing or empty,
	// so an empty state is authored rather than blank.
	Empty Value `toml:"empty"`
}

// Columns is how many columns a view is divided into.
//
// Fixed rather than configurable. Twelve divides cleanly by 2, 3, 4 and 6,
// which covers every arrangement anyone has wanted, and a second number to
// choose is a decision every config author would have to make before they could
// place their first widget.
const Columns = 12

// SpanOrDefault returns how many columns the widget takes, clamped to the grid.
func (w *Widget) SpanOrDefault() int {
	if w.Span <= 0 || w.Span > Columns {
		return Columns
	}
	return w.Span
}

// View shows things. It never changes anything on its own.
//
// Structurally identical to a form: an ordered sequence of requests and display
// blocks where each affects only what comes below. The difference is what
// triggers it and what it produces.
type View struct {
	ID   string `toml:"-"`
	File string `toml:"-"`

	Title string `toml:"title"`
	Icon  string `toml:"icon"`

	// Refresh re-runs the view's chain on a timer. Off when omitted, so a
	// reference view does not generate traffic forever.
	Refresh Duration `toml:"refresh"`

	Request []UseRef `toml:"request"`
	Widget  []Widget `toml:"widget"`

	// Blocks is the document order of Request and Widget entries.
	Blocks []BlockRef `toml:"-"`
}
