package web

import (
	"html/template"

	"github.com/ImGajeed76/klyft/internal/eval"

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

	// RefreshEvery is the interval htmx polls this page on, in milliseconds, empty
	// when the surface does not refresh itself. Separate from Refresh, which is
	// the same interval written for a person to read.
	RefreshEvery string
	// RefreshURL is what to re-fetch on that tick.
	RefreshURL string

	// CanForget is whether this visitor has a credential to clear. False on an
	// instance that reads its credentials from the environment, which has
	// nothing of the visitor's to forget.
	CanForget bool

	// Runs is the run panel. On a page render it carries no rows: what this
	// browser remembers is in its own storage, so the panel asks for itself once
	// the page is up.
	Runs RunPanelView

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
	PostTo      string
	HasPrevious bool
	Button      ActionView
	ID          string // URL-escaped for submit and progress paths.
	Title       string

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

	// RunGone marks a run klyft has no record of: swept after its TTL, lost to
	// a restart, or belonging to something else. A state rather than a failure,
	// because klyft does not know how the work ended, and rather than a 404,
	// because this page is polled and htmx does not swap one.
	RunGone bool

	// IsReview marks the generated final step.
	IsReview bool

	// IsResult marks the screen shown after a run, drawn from the klyft's own
	// [meta]. The review says what is about to happen; this says what did.
	IsResult bool

	// Result is the klyft's [meta], in file order. Empty when the run failed
	// before producing anything; a klyft that declared none never reaches this
	// screen at all.
	Result  []ReviewItem
	OneTime []OneTimeField

	// ResultHref is where the run page's "See results" button goes. Empty when
	// there is nothing to show, so the button is not drawn at all.
	ResultHref string
	RepeatHref string

	// RunBadge is the class for RunOutcome, worked out here rather than in the
	// template, the same as a step's.
	RunBadge string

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

// BadgeClassForOutcome maps a run outcome onto a visual weight.
//
// klyft's own outcomes, not an API's words, so this maps a fixed set rather
// than judging anything. BadgeClassFor is the other one, over a config's tone.
func BadgeClassForOutcome(outcome string) string {
	switch outcome {
	case string(run.OutcomeOK):
		return BadgeGood
	case string(run.OutcomePartial), string(run.OutcomeFailed), string(run.OutcomeError):
		return BadgeBad
	// Warm for all three: klyft cannot say the work went wrong, only that it
	// stopped watching. Timed out is having given up waiting, running is having
	// not finished, lost is no longer having a record.
	case string(run.OutcomeTimedOut), OutcomeRunning, OutcomeLost:
		return BadgeWarn
	default:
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

// OneTimeField names a private result. Only an explicit POST can retrieve it.
type OneTimeField struct {
	Label string
	Path  string
}

// ReviewItem is one collected value on the review step.
type ReviewItem struct {
	Copy       bool
	ValueProse eval.Prose
	Group      string
	Label      string
	Value      string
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
	HelpProse, TextProse, MessageProse, RequiredProse eval.Prose
	HasMessages                                       bool
	Answer                                            any
	RequiredMessage                                   string
	Hidden                                            []HiddenValue
	Automatic                                         bool
	Kind                                              string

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

	Options            []OptionView
	ChoicesUnavailable bool
	// Preserve the answer's reliability at collection time. A later
	// step may already have replaced the same name by review time.
	AnswerUnavailable bool
	// A reliable key can outlive a failed lookup of its display label.
	LabelsUnavailable bool
	SelectionRemoved  bool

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

// ServerValidation lets the server render custom messages, including ones
// that are blank until the user clears the field.
// Native validation would prevent the server from seeing that edit on Next.
func (v KlyftView) ServerValidation() bool {
	for i := range v.Elements {
		if v.Elements[i].HasMessages {
			return true
		}
	}
	return false
}

// SelectedLabelUnavailable reports whether a selection needs a label
// before it can identify an action target or appear in a review.
func (e *ElementView) SelectedLabelUnavailable() bool {
	return e.LabelsUnavailable && len(e.Values) > 0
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
	Disabled bool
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
	FocusOnNavigation bool
	Text              string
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
	Visible bool
	Name    string
	Label   string
	Help    string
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
	ValueProse, EmptyProse      eval.Prose
	Element                     *ElementView
	Unit, Tone                  string
	NewTab                      bool
	TableState                  []HiddenValue
	Page, Pages, Previous, Next int
	URL                         string
	Type                        string
	Label                       string
	Value                       string
	Empty                       string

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

	// Problem says why a quantity widget drew nothing, when the reason is klyft
	// rather than the data.
	//
	// Separate from Empty, which is the config author's sentence for a source
	// with nothing in it. Borrowing that sentence for a value klyft could not
	// read makes the page state a condition that did not happen: "nothing is
	// using memory" above a table listing four services.
	Problem string

	// Track is a progress widget's measurement, or nil when it had no numbers to
	// measure and draws its empty state instead.
	Track *TrackView

	// Bars are a bar widget's rows, already measured against the same scale.
	Bars []BarView

	// Spark is a sparkline's geometry, or nil when there was no series to draw.
	Spark *SparkView

	Columns []ColumnView
	Rows    []RowView

	ActionView
}

// BarView is one row of a bar widget: a name, a number, and how far along the
// shared scale that number sits.
type BarView struct {
	Label string
	Value string
	Track TrackView
}

// ActionView is what a widget or a cell needs to be a button.
type ActionView struct {
	Filters        string
	ConfirmProse   eval.Prose
	Payload        string
	Icon           string
	Post           string
	Href           string
	Confirm        string
	Disabled       bool
	DisabledReason string

	// Label is the button's own words, repeated on the one inside the confirm
	// so it says what it does. Held here rather than read off the widget or the
	// cell, which spell it differently, so the confirm has one shape to render.
	Label string

	// ConfirmID names the dialog holding the question, and is set only when
	// there is one. A confirming action draws as a trigger plus that dialog,
	// so the pair need an id to find each other.
	ConfirmID string

	// ButtonClass is the style modifier, chosen in Go so the mapping from a
	// config word to a class lives in one testable place.
	ButtonClass string
}

// ColumnView is a table header.
type ColumnView struct {
	Align, Sort, Direction string
	Label                  string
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
	Tone                   string
	Align, Display, MenuID string
	NewTab, IconOnly       bool
	Track                  *TrackView
	Actions                []CellView
	Kind                   string // "text", "badge", or "button"
	Text                   string
	Mono                   bool

	BadgeClass string

	// RowName identifies which row a button acts on, so its accessible label
	// can say so rather than reading "Roll back" on every row. It comes from
	// the table's own `row_name`, and is empty when the config declares none.
	RowName string
	ActionView
}

// RunFailed reports whether the run ended as anything but a success.
//
// In Go, not in the template: "ok" is the run package's word, and a template
// that spells it copies a vocabulary nothing keeps in step.
// A run klyft has no record of did not fail. klyft does not know what it did,
// which is a different answer and the one RunGone carries. The exception lives
// here rather than at each call site: a third caller that forgot the guard
// would tell a reader the work went wrong on no evidence.
func (v KlyftView) RunFailed() bool {
	return !v.RunGone && v.RunOutcome != string(run.OutcomeOK)
}

// RunTimedOut reports the one non-success klyft words differently, because it
// stopped waiting rather than being told no.
func (v KlyftView) RunTimedOut() bool { return v.RunOutcome == string(run.OutcomeTimedOut) }

// RepeatIsPrimary reports whether Run another is the main action on this screen.
//
// True when no result screen takes that slot, and never on the result screen
// itself, where the flow has ended.
func (v KlyftView) RepeatIsPrimary() bool { return !v.IsResult && v.ResultHref == "" }

// Theme values for [Page.Theme].
const (
	ThemeDark  = "dark"
	ThemeLight = "light"
)
