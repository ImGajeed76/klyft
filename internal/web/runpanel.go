package web

import "github.com/ImGajeed76/klyft/internal/run"

// The run panel, rendered from what the server still holds merged with the
// history the browser posted up.
//
// klyft has no database, so a finished run leaves the server after its TTL and
// the browser is the only thing that remembers it. That is why the panel is
// drawn from two sources rather than one, and why every row says which of them
// it came from by whether the server could still be asked.

// RunPanelView is the whole panel.
type RunPanelView struct {
	Rows []RunRowView

	// Count is the summary beside the word Runs, already worded.
	Count string

	// Polling is whether anything is still going.
	Polling bool

	// Trigger is what makes the panel ask again, empty when it should not.
	//
	// The server decides, so stopping is a rendered fact rather than a timer
	// somebody has to remember to clear. It asks once on first paint, because
	// only the browser knows what it has stored, and then once a second for as
	// long as something is running.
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
