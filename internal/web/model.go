package web

import (
	"strconv"

	"github.com/ImGajeed76/klyft/internal/run"
)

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

	// Klyft is set on a klyft's stepper page.
	Klyft *KlyftView
}

// KlyftView is a klyft mid-flight.
type KlyftView struct {
	ID    string
	Title string

	// Steps are every step, so the progress indicator can show where you are
	// in the whole flow rather than only what is on screen.
	Steps   []StepMarker
	Current int

	// Elements are the controls on the current step, already evaluated.
	Elements []ElementView

	// Review lists what has been collected, shown on the generated final step.
	Review []ReviewItem

	// Values carries everything collected so far as hidden inputs.
	//
	// klyft has no database and no session: the browser holds the in-progress
	// state and posts it back each time. That is also why closing the tab loses
	// a half-finished klyft, which is the honest tradeoff.
	Values []HiddenValue

	// Running and the fields below describe a submit in flight, which replaces
	// the form entirely. There is nothing left to fill in and nothing useful to
	// go back to, so the screen shows only what is happening.
	Running    bool
	RunID      string
	RunDone    bool
	RunOutcome string
	RunMessage string
	RunSteps   []RunStepView

	// IsReview marks the generated final step.
	IsReview bool
	// CanSubmit is false while a required value is still missing.
	CanSubmit bool

	Error string
}

// RunStepView is one request within a running submit.
type RunStepView struct {
	Request string
	Outcome string
	Message string
	Polls   int
	Elapsed string
	Badge   string
}

// Outcomes klyft adds around the executor's own.
//
// A request that has not run has no outcome the executor could produce, but a
// screen showing progress has to say the work exists and is coming.
const (
	OutcomeRunning = "running"
	OutcomePending = "pending"
)

// InFlight reports whether this step is still going.
func (r RunStepView) InFlight() bool { return r.Outcome == OutcomeRunning }

// BadgeClassForOutcome maps a run outcome onto a visual weight.
//
// Separate from BadgeClassFor, which maps an upstream's own status words into a
// guess. These are klyft's own outcomes, so there is nothing to guess at.
func BadgeClassForOutcome(outcome string) string {
	switch run.Outcome(outcome) {
	case run.OutcomeOK:
		return BadgeGood
	case run.OutcomeFailed, run.OutcomeError:
		return BadgeBad
	case run.OutcomeTimedOut:
		return BadgeWarn
	case run.OutcomeSkipped:
		return BadgeIdle
	default:
		// Running is warm because something is happening. Pending, and anything
		// unrecognised, is idle.
		if outcome == OutcomeRunning {
			return BadgeWarn
		}
		return BadgeIdle
	}
}

// StepMarker is one dot in the progress indicator.
type StepMarker struct {
	Title string
	Done  bool
	Here  bool
}

// HiddenValue is one collected value carried between steps.
type HiddenValue struct {
	Name  string
	Value string
}

// ReviewItem is one collected value on the review step.
type ReviewItem struct {
	Label string
	Value string
	// Secret marks a value that must not be shown back, so a password does not
	// appear in plain text on the confirmation screen.
	Secret bool
}

// ElementView is one form control, evaluated and ready to draw.
type ElementView struct {
	Kind  string
	Name  string
	Label string
	Help  string

	Value       string
	Placeholder string
	Text        string

	Options []OptionView

	Required bool
	Disabled bool
	Invalid  bool
	Message  string

	// Native constraints lifted from the first validate rule, so the browser
	// participates rather than leaving every check to a round trip.
	Min       string
	Max       string
	Step      string
	MinLength string
	MaxLength string
	Pattern   string

	postTo string
}

// SetPostTo records where this control posts a change.
func (e *ElementView) SetPostTo(url string) { e.postTo = url }

// PostTo is where this control posts a change.
//
// A field on the view rather than a template literal, so the target lives in
// one place and a control cannot be wired to the wrong klyft.
func (e ElementView) PostTo() string { return e.postTo }

// OptionView is one choice in a select, multiselect, or radio.
type OptionView struct {
	Value    string
	Label    string
	Selected bool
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

// GapRem is the space between grid cells, in rem.
const GapRem = 1.0

// RowHeight returns a CSS length that makes a cell square.
//
// Spreadsheet coordinates only mean anything if a cell is a cell: A1:C3 has to
// describe a 3 by 3 square, not a 3 by 3 arrangement of oblongs. A fixed row
// height would make the same coordinates describe a different shape at every
// window width.
//
// Container query units are what make it work: the row height is derived from
// the grid's own inline size, so it tracks the column width exactly. The grid
// is wrapped in an element carrying container-type, because a container cannot
// query itself.
func (g Grid) RowHeight() string {
	// A scale of zero would divide by nothing. The config layer supplies the
	// default; this only guards against a page built without one, and does not
	// restate what that default is.
	if g.Scale <= 0 {
		return "auto"
	}
	// Total gap between n columns is (n-1) gaps, which has to come off before
	// dividing, or every cell would be a gap's worth too tall.
	gaps := float64(g.Scale-1) * GapRem
	return "calc((100cqw - " + trimFloat(gaps) + "rem) / " + strconv.Itoa(g.Scale) + ")"
}

// trimFloat renders a length without a trailing ".0", since "11rem" reads
// better than "11.0rem" in a style attribute someone may be debugging.
func trimFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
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
