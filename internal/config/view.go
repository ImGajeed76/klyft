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

// ScrollAxis names the axis a view scrolls along. The other axis is fixed.
type ScrollAxis string

const (
	// ScrollVertical fixes the column count and grows downward, which is how
	// every web page and every spreadsheet already behaves.
	ScrollVertical ScrollAxis = "vertical"
	// ScrollHorizontal fixes the row count and grows rightward, for displays
	// where vertical space is what is constrained.
	ScrollHorizontal ScrollAxis = "horizontal"
)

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

// Widget is one thing displayed on a view's grid.
type Widget struct {
	Type WidgetType `toml:"type"`

	// From and To are the inclusive corners of the widget's rectangle.
	From Cell `toml:"from"`
	To   Cell `toml:"to"`

	Label string `toml:"label"`

	// Value is what a stat, text, or badge displays.
	Value Expr `toml:"value"`

	// Source is the list a table iterates.
	Source Expr `toml:"source"`

	Column []Column `toml:"column"`

	// Action makes this widget a button.
	Action

	// Visible matters more here than on an element: two widgets may share cells
	// only when their visibility conditions can be proven mutually exclusive.
	Visible  Expr `toml:"visible"`
	Disabled Expr `toml:"disabled"`

	// Empty is shown in place of the widget when its data is missing or empty,
	// so an empty state is authored rather than blank.
	Empty Value `toml:"empty"`
}

// Rect returns the widget's grid rectangle.
func (w *Widget) Rect() Rect { return Rect{From: w.From, To: w.To} }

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

	// Scroll names the axis that grows. Defaults to vertical.
	Scroll ScrollAxis `toml:"scroll"`

	// GridScale is the number of cells along the fixed axis: columns when
	// scrolling vertically, rows when scrolling horizontally.
	GridScale int `toml:"grid_scale"`

	// Refresh re-runs the view's chain on a timer. Off when omitted, so a
	// reference view does not generate traffic forever.
	Refresh Duration `toml:"refresh"`

	Request []UseRef `toml:"request"`
	Widget  []Widget `toml:"widget"`

	// Blocks is the document order of Request and Widget entries.
	Blocks []BlockRef `toml:"-"`
}

// ScrollOrDefault returns the scroll axis, defaulting to vertical.
func (v *View) ScrollOrDefault() ScrollAxis {
	if v.Scroll == "" {
		return ScrollVertical
	}
	return v.Scroll
}

// DefaultGridScale is the fixed-axis size used when a view does not set one.
// Twelve divides cleanly by 2, 3, 4, and 6, which covers most arrangements.
const DefaultGridScale = 12

// GridScaleOrDefault returns the fixed-axis size, defaulting to DefaultGridScale.
func (v *View) GridScaleOrDefault() int {
	if v.GridScale <= 0 {
		return DefaultGridScale
	}
	return v.GridScale
}
