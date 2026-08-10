package web

import "github.com/ImGajeed76/klyft/internal/run"

// The run panel, rendered from the ids the browser posted up: what the server
// still holds for each, and what the browser stored for the rest.
//
// A run the browser remembers and the server cannot confirm is drawn as lost.
// That is the only place the two sources are told apart on screen.

// The names the panel posts under. Three things spell them and only the server
// can use the constant: the template writes the markup and app.js fills the
// history in on its way out, so a test pins each of those instead.
//
// That is why they are constants at all. A rename in Go alone leaves the
// browser posting the old name, so the server parses nothing, echoes an empty
// merge back, and the script saves that over everything this browser
// remembered.
const (
	HistoryField = "history"
	OpenField    = "open"
)

// RunsOpenCookie records whether the panel is open, so the shell renders at its
// final height instead of growing one once the script runs.
//
// Declared here for the same reason as the field names: the script writes it,
// the server reads it, and a rename in Go alone leaves the browser setting the
// old name. The server then always renders the panel shut and the script opens
// it after first paint, which is the layout shift this cookie exists to avoid.
const RunsOpenCookie = "klyft-runs-open"

// RunPanelPath is where the panel posts what this browser stored.
//
// Declared for the same reason as the field names, and the quietest of them
// when it drifts: the route and the template's hx-post are the only two
// spellings, so a rename on one side 404s. app.js deliberately swallows the
// panel's own errors, since a failed redraw recording itself as a run would
// fill the history with rows about the history, so the panel simply sits there
// saying nothing has run from this browser yet.
const RunPanelPath = "/runs"

// The event that tells the panel a run has begun, and the keys it carries.
//
// Here for the same reason and with the same risk: the server writes them into
// an HX-Trigger header, app.js reads them off e.detail, and a rename in Go
// alone leaves the listener's guard bailing on an undefined id. Nothing errors;
// runs simply stop appearing.
const (
	RunStartedEvent = "klyft:run-started"
	RunFieldID      = "id"
	RunFieldRequest = "request"
	RunFieldKind    = "kind"
)

// RunPanelView is the whole panel.
type RunPanelView struct {
	Rows []RunRowView

	// Count is the summary beside the word Runs, already worded.
	Count string

	// Swapped marks the copy a redraw returns. The count sits in the summary,
	// outside what the form replaces, so it only reaches the page as an
	// out-of-band swap, and only then.
	Swapped bool

	// Polling is whether anything is still going.
	Polling bool

	// Trigger is what makes the panel ask again, empty when it should not, so
	// stopping is a rendered fact rather than a timer somebody must clear. Once
	// on first paint, since only the browser knows what it stored, then once a
	// second while anything runs.
	Trigger string

	// History is the merged list, JSON, for the hidden field. It goes down as
	// the value the browser stores back, so the field the panel posts is the
	// same field it receives.
	History string

	// Open is which rows the reader has expanded, posted back so a swap mid-poll
	// does not collapse them.
	Open map[string]bool
}

// RunRowView is one run in the panel.
type RunRowView struct {
	ID string

	// Label is what to call it: the config's own title, or the request id when
	// it named none. Titled says which, because an id is set in the mono face.
	Label  string
	Titled bool

	Outcome string
	Badge   string
	Elapsed string
	Message string

	// IsKlyft decides the whole row's shape. A klyft expands to the requests it
	// ran; a request opens its own details, and neither borrows the other's.
	IsKlyft bool

	// ResultHref is where a klyft's own result screen is, empty when it recorded
	// nothing worth linking to.
	ResultHref string

	// Details are the pairs a request recorded, shown in its popover.
	Details []run.Detail

	// Steps are the requests a klyft ran.
	Steps []RunStepRowView

	// PopoverID names the details popover, empty when there is nothing to open.
	PopoverID string

	// StepsID names the list a klyft expands to, for the checkbox that reveals
	// it and for the label that points at it.
	StepsID string

	// Expanded is whether this klyft's steps are showing.
	Expanded bool
}

// Opens reports whether the row has anything behind it.
func (r RunRowView) Opens() bool { return r.IsKlyft || r.PopoverID != "" }

// RunStepRowView is one request inside a klyft's row.
type RunStepRowView struct {
	Label   string
	Titled  bool
	Outcome string
	Badge   string
	Elapsed string
	Message string

	Details   []run.Detail
	PopoverID string
}

// OutcomeLost is what a run becomes when the browser remembers starting it and
// the server has no record.
//
// Not a failure: klyft does not know how the work ended, only that it can no
// longer say. A restart and a swept TTL both land here.
const OutcomeLost = "lost"

// LostMessage explains the state above, in one place because the panel and its
// tests both quote it.
const LostMessage = "The server restarted or forgot this run; whether it finished is unknown."
