package web

// Page is what every template receives.
//
// Templates get plain data, never config types. That keeps rendering decisions
// out of the templates and in Go where they can be tested, and it means a
// template cannot accidentally reach into a request definition and evaluate
// something.
type Page struct {
	SiteTitle string
	Title     string

	// Theme is "dark", "light", or empty.
	//
	// Empty means the server does not know and the browser decides before first
	// paint. Set it only from a stored preference: rendering a guess here and
	// letting the client correct it is what produces a flash.
	Theme string

	Sidebar []NavEntry

	// Refresh is a human-readable interval shown in the top bar, empty when the
	// surface does not poll.
	Refresh string

	Grid    Grid
	Widgets []WidgetView

	// Notice is a banner above the content, used when something went wrong at
	// the page level rather than in one widget.
	Notice *Notice
	// Message replaces the content entirely, for a page that is only a message.
	Message *Message
	// Unlock is set on the credential prompt.
	Unlock *Unlock
}

// Notice kinds.
const (
	NoticeBad  = "bad"
	NoticeWarn = "warn"
	NoticeInfo = "info"
)

// Notice is a banner explaining a page-level problem.
//
// It exists because a failed request leaves its outputs unset, so widgets
// downstream render empty. Without a banner a reader concludes the data really
// is empty, when in fact the upstream is down.
type Notice struct {
	Kind string
	Text string
	// More counts additional problems beyond the one shown, so the banner can
	// say there were others without listing all of them.
	More int
}

// Message is a full-page message inside the normal shell.
type Message struct {
	Title string
	Body  string
	Hint  string
}

// Unlock is the credential prompt.
type Unlock struct {
	Fields []UnlockField
	Error  string
}

// UnlockField is one credential a visitor must supply.
type UnlockField struct {
	Name  string
	Label string
	Help  string
}

// NavEntry is one sidebar row.
type NavEntry struct {
	Name    string
	Icon    string
	Href    string
	Active  bool
	Divider bool
}

// Grid describes the layout a view's widgets are placed on.
type Grid struct {
	// Scale is the number of cells along the fixed axis.
	Scale int
}

// WidgetView is one widget, already evaluated and ready to draw.
//
// Everything here is a rendered value rather than an expression: evaluation
// happens in Go, so a template failure cannot be caused by a config author's
// expression and a template cannot silently skip one.
type WidgetView struct {
	Type  string
	Label string
	Value string
	Empty string

	// Grid placement, already converted from spreadsheet coordinates into
	// one-based CSS grid lines and spans.
	Col     int
	Row     int
	ColSpan int
	RowSpan int

	// BadgeClass is the status modifier, chosen in Go so the mapping from a
	// value to a meaning lives in one testable place.
	BadgeClass string

	Columns []ColumnView
	Rows    []RowView

	// Action fields, set when the widget is a button.
	Icon        string
	Post        string
	Href        string
	Confirm     string
	Disabled    bool
	Destructive bool
}

// ColumnView is a table header.
type ColumnView struct {
	Label string
}

// RowView is one table row.
type RowView struct {
	Cells []CellView
}

// CellView is one table cell.
//
// Kind decides which shape draws it, so the template branches on data rather
// than re-deriving what a cell is from its contents.
type CellView struct {
	Kind string // "text", "badge", or "button"
	Text string
	Mono bool

	BadgeClass string

	// RowName identifies which row a button acts on, so its accessible label
	// says "Reboot web-01" rather than just "Reboot". During an incident that
	// is the difference between restarting the right guest and the wrong one.
	RowName     string
	Icon        string
	Post        string
	Href        string
	Confirm     string
	Disabled    bool
	Destructive bool
}

// Theme values for [Page.Theme].
const (
	ThemeDark  = "dark"
	ThemeLight = "light"
)

// Badge classes, matching the component layer in app.src.css.
const (
	BadgeGood = "k-badge-good"
	BadgeWarn = "k-badge-warn"
	BadgeBad  = "k-badge-bad"
	BadgeIdle = "k-badge-idle"
)

// BadgeClassFor maps an upstream status word onto a visual weight.
//
// klyft does not know any particular API, so this recognises the words that
// recur across them and leaves anything else neutral. Guessing wrong in the
// alarming direction would be worse than not guessing: a green-looking failure
// misleads, and a neutral unknown merely does not help.
func BadgeClassFor(value string) string {
	switch normalizeStatus(value) {
	case "running", "ok", "up", "online", "active", "healthy", "success", "succeeded", "ready", "available":
		return BadgeGood
	case "pending", "starting", "stopping", "creating", "waiting", "degraded", "warning", "unknown":
		return BadgeWarn
	case "error", "failed", "failure", "unhealthy", "down", "offline", "crashed":
		return BadgeBad
	case "stopped", "paused", "suspended", "disabled", "idle", "inactive":
		return BadgeIdle
	default:
		return BadgeIdle
	}
}

// normalizeStatus lowercases and trims so "Running" and "RUNNING" match.
func normalizeStatus(v string) string {
	out := make([]rune, 0, len(v))
	for _, r := range v {
		switch {
		case r >= 'A' && r <= 'Z':
			out = append(out, r+('a'-'A'))
		case r == ' ' || r == '\t' || r == '\n':
			// Skip surrounding and internal whitespace rather than trimming
			// twice; status words never contain a meaningful space.
		default:
			out = append(out, r)
		}
	}
	return string(out)
}
