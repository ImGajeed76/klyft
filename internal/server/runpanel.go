package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ImGajeed76/klyft/internal/run"
	"github.com/ImGajeed76/klyft/internal/web"
)

// The run panel. One request does both the poll and the draw: the browser posts
// what it stored and swaps in the rows the server returns.

// storedRun is one run as the browser kept it.
//
// The shape encodeHistory echoes back, read in again. Fields the panel does not
// draw are left out rather than parsed and ignored: what is not here cannot be
// rendered, which is the useful half of not trusting this input.
type storedRun struct {
	ID      string       `json:"id"`
	Request string       `json:"request"`
	Kind    string       `json:"kind"`
	Title   string       `json:"title"`
	Outcome string       `json:"outcome"`
	Message string       `json:"message"`
	Started string       `json:"started"`
	Elapsed string       `json:"elapsed"`
	Result  string       `json:"result"`
	Done    bool         `json:"done"`
	Details []run.Detail `json:"details"`
	Steps   []storedStep `json:"steps"`
}

// storedStep is one request inside a stored klyft run.
type storedStep struct {
	Request string       `json:"request"`
	Title   string       `json:"title"`
	Outcome string       `json:"outcome"`
	Message string       `json:"message"`
	Elapsed string       `json:"elapsed"`
	Details []run.Detail `json:"details"`
}

// maxStoredRuns is how many the panel will read out of one post.
//
// A bound on the work klyft does for whatever arrives in a field, not a guard
// against the visitor, who can already reach everything this instance can.
//
// Deliberately above whatever the browser keeps, so it never silently deletes:
// the merged list is echoed back and saved, and a server that trimmed it below
// the browser's own ceiling would throw runs away on every poll.
const maxStoredRuns = 500

// maxHistoryBytes bounds the field itself, since the cap above is only known
// after parsing.
const maxHistoryBytes = 1 << 20

// handleRunPanel redraws the panel from the history the browser posted.
func (s *Server) handleRunPanel(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxHistoryBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "history too large", http.StatusRequestEntityTooLarge)
		return
	}

	view := s.runPanelView(r.PostForm.Get(web.HistoryField), r.PostForm[web.OpenField])
	view.Swapped = true
	if err := s.tmpl.Render(w, http.StatusOK, "runpanel-swap", view); err != nil {
		s.log.Error("run panel", "error", err)
	}
}

// runPanelView answers about the ids the browser posted, and no others.
//
// The server wins wherever both have a run: it is the one that watched the work.
// A run only the browser has is either finished and swept, which it already
// recorded in full, or unfinished and lost, which is a state rather than a
// failure because klyft cannot say how it ended.
//
// Never what the store happens to hold. A run id is the capability, which is
// why the run routes ask for no credential; listing them here would hand every
// id to anyone who can reach the port, along with the [meta] each one carries.
func (s *Server) runPanelView(history string, open []string) web.RunPanelView {
	stored := parseHistory(history)

	expanded := make(map[string]bool, len(open))
	for _, id := range open {
		expanded[id] = true
	}

	view := web.RunPanelView{Open: expanded}
	merged := make([]storedRun, 0, len(stored))
	seen := make(map[string]bool, len(stored))

	for _, item := range stored {
		if item.ID == "" || seen[item.ID] {
			continue
		}
		seen[item.ID] = true

		if rec, ok := s.runs.Get(item.ID); ok {
			item = s.storedFromRun(rec)
		} else if !item.Done {
			item.Done = true
			item.Outcome = web.OutcomeLost
			item.Message = web.LostMessage
		}
		merged = append(merged, item)
	}

	for i := range merged {
		view.Rows = append(view.Rows, s.runRowView(merged[i], expanded))
		if !merged[i].Done {
			view.Polling = true
		}
	}
	view.Count = runCount(len(merged), countRunning(merged))
	view.History = encodeHistory(merged)
	if view.Polling {
		view.Trigger = "load delay:1s"
	}
	return view
}

// seedRunPanel is the panel as a page first draws it: empty, and asking once.
//
// The server cannot know what this browser has stored, so the first render
// carries no rows and the answer to that one request fills them in.
func seedRunPanel() web.RunPanelView {
	// Through the same two functions a redraw uses, so first paint and one
	// second later cannot word the empty panel differently.
	return web.RunPanelView{
		Count:   runCount(0, 0),
		History: encodeHistory(nil),
		Trigger: "load",
	}
}

// countRunning is how many of the merged runs have not finished.
func countRunning(runs []storedRun) int {
	n := 0
	for i := range runs {
		if !runs[i].Done {
			n++
		}
	}
	return n
}

// runCount words the summary beside the panel's name.
//
// Whether anything is still going is `running > 0` and not a second argument,
// because two ways of asking one question can disagree, and this one would
// disagree by saying "0 running".
func runCount(total, running int) string {
	switch {
	case total == 0:
		return "none yet"
	case running > 0:
		return strconv.Itoa(running) + " running"
	case total == 1:
		return "1 run"
	default:
		return strconv.Itoa(total) + " runs"
	}
}

// parseHistory reads the posted field, taking nothing on a field that is not
// what it claims to be.
func parseHistory(history string) []storedRun {
	if history == "" {
		return nil
	}
	var out []storedRun
	if err := json.Unmarshal([]byte(history), &out); err != nil {
		return nil
	}
	if len(out) > maxStoredRuns {
		out = out[:maxStoredRuns]
	}
	return out
}

// encodeHistory writes the merged list back for the browser to store.
func encodeHistory(runs []storedRun) string {
	if len(runs) == 0 {
		return "[]"
	}
	out, err := json.Marshal(runs)
	if err != nil {
		return "[]"
	}
	return string(out)
}

// storedFromRun is what the server knows, in the shape the browser keeps.
func (s *Server) storedFromRun(rec *Run) storedRun {
	out := storedRun{
		ID:      rec.ID,
		Request: rec.Request,
		Kind:    rec.Kind,
		Title:   rec.Title,
		Outcome: rec.Outcome,
		Message: rec.Message,
		Started: rec.Started.UTC().Format(time.RFC3339),
		Details: rec.Details,
		Done:    rec.Done(),
	}
	if rec.Done() {
		out.Elapsed = roundElapsed(rec.Finished.Sub(rec.Started))
		out.Result = s.resultHref(rec)
	}
	for _, st := range rec.Steps {
		out.Steps = append(out.Steps, storedStep{
			Request: st.Request,
			Title:   st.Title,
			Outcome: st.Outcome,
			Message: st.Message,
			Elapsed: roundElapsed(st.Elapsed),
			Details: st.Details,
		})
	}
	return out
}

// ownResultPath keeps a result link only if it is one klyft writes.
//
// The row for a run the server no longer holds is whatever the browser posted,
// which is the design: the browser is the durable record. The link is the one
// part of it klyft renders as an address rather than as text, so it is the one
// part worth checking. klyft only ever writes its own result path, and a row in
// klyft's panel should not send a reader somewhere klyft did not choose.
//
// Not a hole being closed. Reaching this needs same-origin control of the
// browser's storage already, and html/template refuses a javascript: URL on its
// own. This is about the addresses it would render happily.
func ownResultPath(href string) string {
	if strings.HasPrefix(href, klyftResultPrefix) {
		return href
	}
	return ""
}

// runRowView renders one merged run.
func (s *Server) runRowView(item storedRun, expanded map[string]bool) web.RunRowView {
	row := web.RunRowView{
		ID:         item.ID,
		Label:      labelOr(item.Title, item.Request),
		Titled:     item.Title != "",
		Outcome:    outcomeOr(item.Outcome),
		Badge:      web.BadgeClassForOutcome(item.Outcome),
		Elapsed:    elapsedOr(item.Elapsed, item.Started, item.Done),
		Message:    item.Message,
		IsKlyft:    item.Kind == KindKlyft,
		ResultHref: ownResultPath(item.Result),
		Details:    item.Details,
		StepsID:    "run-steps-" + item.ID,
		Expanded:   expanded[item.ID],
	}

	// Only a request has details of its own. A klyft's row expands to the
	// requests it ran, each of which carries its own.
	if !row.IsKlyft && (len(item.Details) > 0 || item.Message != "") {
		row.PopoverID = "run-details-" + item.ID
	}

	for i, st := range item.Steps {
		step := web.RunStepRowView{
			Label:   labelOr(st.Title, st.Request),
			Titled:  st.Title != "",
			Outcome: outcomeOr(st.Outcome),
			Badge:   web.BadgeClassForOutcome(st.Outcome),
			Elapsed: st.Elapsed,
			Message: st.Message,
			Details: st.Details,
		}
		if len(st.Details) > 0 || st.Message != "" {
			step.PopoverID = "run-step-" + item.ID + "-" + strconv.Itoa(i)
		}
		row.Steps = append(row.Steps, step)
	}
	return row
}

// labelOr is what to call a run or a step: its config's own title, or the id it
// was declared under.
func labelOr(title, request string) string {
	if title != "" {
		return title
	}
	return request
}

// outcomeOr names the state of something that has not reported one yet.
func outcomeOr(outcome string) string {
	if outcome == "" {
		return web.OutcomeRunning
	}
	return outcome
}

// elapsedOr is how long it took, or how long it has been going.
//
// Counted here rather than ticked in the browser: the panel already re-renders
// while anything is running, so a second mechanism moving the same number would
// only be one that disagrees between ticks.
func elapsedOr(elapsed, started string, done bool) string {
	if done {
		return elapsed
	}
	begun, err := time.Parse(time.RFC3339, started)
	if err != nil {
		return ""
	}
	secs := int(time.Since(begun).Round(time.Second).Seconds())
	if secs < 0 {
		secs = 0
	}
	return strconv.Itoa(secs) + "s"
}
