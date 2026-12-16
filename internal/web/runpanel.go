package web

import (
	"strconv"

	"github.com/ImGajeed76/klyft/internal/run"
)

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
// Declared here for the same reason as the field names: the script writes it
// and the server reads it, so a test pins the script's spelling.
const RunsOpenCookie = "klyft-runs-open"

// RunPanelPath is where the panel posts what this browser stored.
//
// The route and the template's hx-post are the two spellings, so a rename on
// one side 404s. A test pins the template's.
const RunPanelPath = "/runs"

// The event that tells the panel a run has begun, and the keys it carries.
//
// The server writes them into an HX-Trigger header and app.js reads them off
// e.detail, so a test pins each spelling the script uses.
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

	// Details are the pairs a request recorded, shown in its dialog.
	Details []run.Detail

	// Steps are the requests a klyft ran.
	Steps []RunStepRowView

	// DialogID names the details dialog, empty when there is nothing to open.
	DialogID string

	// StepsID names the list a klyft expands to, for the checkbox that reveals
	// it and for the label that points at it.
	StepsID string

	// Expanded is whether this klyft's steps are showing.
	Expanded bool
}

// Opens reports whether the row has anything behind it.
func (r RunRowView) Opens() bool { return r.IsKlyft || r.DialogID != "" }

// RunStepRowView is one request inside a klyft's row.
type RunStepRowView struct {
	Label   string
	Titled  bool
	Outcome string
	Badge   string
	Elapsed string
	Message string

	Details  []run.Detail
	DialogID string
}

// ResultRow presents a finished step in What ran. The same step can also
// appear in the Runs panel, so the two dialogs must have distinct IDs.
func (s RunStepView) ResultRow(index int) RunStepRowView {
	row := RunStepRowView{
		Label:   s.Request,
		Outcome: s.Outcome,
		Badge:   s.Badge,
		Message: s.Message,
		Details: s.Details,
	}
	if s.Title != "" {
		row.Label = s.Title
		row.Titled = true
	}
	if len(s.Details) > 0 || s.Message != "" {
		row.DialogID = "result-step-" + strconv.Itoa(index)
	}
	return row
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
