package config

// WidgetType names a kind of view widget.
type WidgetType string

// The widget catalog. Deliberately small: each one binds to a value or a list
// and renders it, so none of them assumes anything about the shape an arbitrary
// API returns. A graph would, which is why there isn't one yet.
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

// Column is one column of a table widget.
//
// A column binding to a list is data binding, not layout, which is why the
// table widget is allowed to have children while nothing else is.
type Column struct {
	Label string     `toml:"label"`
	Type  WidgetType `toml:"type"`

	// Value is evaluated per row, with the row's fields in scope.
	Value Expr `toml:"value"`

	// Badge renders the value as a status pill rather than plain text.
	Badge bool `toml:"badge"`

	// Request and Klyft make this column a button. A button either fires one
	// request or opens a klyft; anything needing several steps is a klyft, so
	// views never become a second orchestration engine.
	Request string          `toml:"request"`
	Klyft   string          `toml:"klyft"`
	Input   map[string]Expr `toml:"input"`

	// Confirm is the question asked before a button fires. A mutating button
	// without one is a misclick away from damage.
	Confirm Value `toml:"confirm"`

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

	// Request and Klyft make this widget a button, as on a column.
	Request string          `toml:"request"`
	Klyft   string          `toml:"klyft"`
	Input   map[string]Expr `toml:"input"`
	Confirm Value           `toml:"confirm"`

	// Visible and Disabled are ordinary expressions.
	//
	// Visible matters more here than on an element: two widgets may share cells
	// only when klyft can prove their visibility conditions are mutually
	// exclusive. See the overlap check in validation.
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
