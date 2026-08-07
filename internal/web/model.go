package web

import (
	"html/template"

	"github.com/ImGajeed76/klyft/internal/run"
)

// SpanClass is the Tailwind column span for a widget.
//
// A class rather than an inline style, so the breakpoint rule rides along:
// below md every widget is full width, since 3-of-12 is a sliver on a phone.
//
// Spelled out rather than built: Tailwind scans source for literals, so a
// computed class name never reaches the stylesheet.
func (w WidgetView) SpanClass() template.HTMLAttr {
	classes := [...]string{
		"md:col-span-1", "md:col-span-2", "md:col-span-3", "md:col-span-4",
		"md:col-span-5", "md:col-span-6", "md:col-span-7", "md:col-span-8",
		"md:col-span-9", "md:col-span-10", "md:col-span-11", "md:col-span-12",
	}
	if w.Span < 1 || w.Span > len(classes) {
		w.Span = len(classes)
	}
	//nolint:gosec // G203: the class comes from the table above, never from a
	// config or upstream value. Only the index is computed.
	return template.HTMLAttr("col-span-12 " + classes[w.Span-1])
}

// Page is what every template receives.
//
// Templates get plain data, never config types. That keeps rendering decisions
// out of the templates and in Go where they can be tested, and it means a
// template cannot accidentally reach into a request definition and evaluate
// something.
type Page struct {
	SiteTitle string
	Title     string

	// Nonce is what this response's content security policy admits, repeated on
	// the one inline script so it may run.
	Nonce string

	// Theme is "dark", "light", or empty.
	//
	// Empty means the server does not know and the browser decides before first
	// paint. Set it only from a stored preference: rendering a guess here and
	// letting the client correct it is what produces a flash.
	Theme string

	// ThemeCSS overrides the stylesheet's built-in tokens, empty when the
	// config asks for the default.
	//
	// Inline rather than a second stylesheet: it is a couple of hundred bytes,
	// a separate file would be a second request before first paint, and every
	// asset klyft serves is embedded anyway.
	ThemeCSS template.CSS

	Sidebar []NavEntry

	// RefreshEvery is the interval htmx polls this page on, in seconds, empty
	// when the surface does not refresh itself. Separate from Refresh, which is
	// the same interval written for a person to read.
	RefreshEvery string
	// RefreshURL is what to re-fetch on that tick.
	RefreshURL string

	// CanForget is whether this visitor has a credential to clear. False on an
	// instance that reads its credentials from the environment, which has
	// nothing of the visitor's to forget.
	CanForget bool

	// RunsOpen is whether the run panel is drawn open.
	//
	// Server-rendered from a cookie the page writes, because a panel that opens
	// itself after first paint shrinks the region above it and moves whatever
	// the reader was already looking at.
	RunsOpen bool

	// Refresh is a human-readable interval shown in the top bar, empty when the
	// surface does not poll.
	Refresh string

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

	// Submits is whether this step is where the flow ends, and so carries Run
	// rather than Next. Usually the review, but a klyft that turns the review
	// off ends on its last step and still has to be sendable.
	Submits bool
}

// RunStepView is one request within a running submit.
type RunStepView struct {
	Request string
	Outcome string
	Message string
	Polls   int
	Elapsed string
	Badge   string

	// Title is what the request's meta block called this run, empty when it
	// said nothing. Details are the rest of the pairs.
	//
	// run.Detail rather than a view type of our own: it is two strings the
	// template prints, so a second definition would only be a copy to keep in
	// step. This package already renders run.Outcome the same way.
	Title   string
	Details []run.Detail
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
	// Field is the wire name, not the config name.
	Field string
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

// ToggleOn is the checkbox's value attribute, written by the template. An
// unchecked box posts nothing at all, so its hidden companion posts "" and
// ToggleOff is only how an off toggle reads back.
const (
	ToggleOn  = "true"
	ToggleOff = "false"
)

// ElementView is one form control, evaluated and ready to draw.
type ElementView struct {
	Kind string

	// Name is what the config calls this control, and what its own form's
	// expressions read.
	Name string

	// Field is the wire name: Name namespaced by the step it belongs to.
	Field string

	Label string
	Help  string

	Value string

	// Values is every value collected for this control, for the ones that take
	// more than one. A multiselect keeping only its last option was what made
	// it look broken; Value alone cannot express three choices.
	Values []string

	Placeholder string
	Text        string

	Options []OptionView

	Required bool
	Disabled bool
	Invalid  bool
	Message  string

	// Checked is whether a toggle draws as on. Not derivable in the template:
	// Value holds the text "false", which tests as non-empty.
	Checked bool

	// Collects is false for a label, which renders prose and answers nothing.
	Collects bool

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

// Notice is a banner explaining a page-level problem.
//
// It exists because a failed request leaves its outputs unset, so widgets
// downstream render empty. Without a banner a reader concludes the data really
// is empty, when in fact the upstream is down.
//
// There is no severity, because there is one reason a notice appears and it is
// always bad news. A kind with a single value is a decision nobody makes.
type Notice struct {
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

	// DOMID is unique within a page, for wiring a label to what it names. Not
	// the label text: labels repeat and contain spaces.
	DOMID string

	// Span is how many of the twelve columns the widget takes.
	Span int

	// MaxHeight caps the widget, as a CSS length. Empty means it is as tall as
	// its content.
	MaxHeight string

	// BadgeClass is the status modifier, chosen in Go so the mapping from a
	// value to a meaning lives in one testable place.
	BadgeClass string

	Columns []ColumnView
	Rows    []RowView

	// Action fields, set when the widget is a button.
	Icon     string
	Post     string
	Href     string
	Confirm  string
	Disabled bool

	// ButtonClass is the style modifier, chosen in Go so the mapping from a
	// config word to a class lives in one testable place.
	ButtonClass string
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
	RowName  string
	Icon     string
	Post     string
	Href     string
	Confirm  string
	Disabled bool

	// ButtonClass is the style modifier, chosen in Go so the mapping from a
	// config word to a class lives in one testable place.
	ButtonClass string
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

// Button style classes, one per shadcn variant.
const (
	ButtonDefault     = "k-btn-primary"
	ButtonSecondary   = "k-btn-secondary"
	ButtonDestructive = "k-btn-destructive"
	ButtonOutline     = "k-btn-quiet"
	ButtonGhost       = "k-btn-ghost"
	ButtonLink        = "k-btn-link"
)

// ButtonClassFor maps a config's style word onto a class.
//
// In Go rather than in the template, so the mapping is one testable thing and a
// template cannot quietly render an unstyled button by misspelling a branch.
// An unknown word falls back to the default, which loading has already
// rejected; this only guards a view built without validation.
func ButtonClassFor(style string) string {
	switch style {
	case "secondary":
		return ButtonSecondary
	case "destructive":
		return ButtonDestructive
	case "outline":
		return ButtonOutline
	case "ghost":
		return ButtonGhost
	case "link":
		return ButtonLink
	default:
		return ButtonDefault
	}
}
