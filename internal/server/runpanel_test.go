package server

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/web"
)

// postPanel asks for a redraw with the given stored history.
func postPanel(t *testing.T, s *Server, history string, open ...string) string {
	t.Helper()

	form := url.Values{web.HistoryField: {history}}
	for _, id := range open {
		form.Add(web.OpenField, id)
	}
	w := post(t, s, "/runs", form, unlocked())
	if w.Code != 200 {
		t.Fatalf("panel: got %d", w.Code)
	}
	return w.Body.String()
}

// A row for a run the server has swept is whatever the browser posted, which is
// the design. The link is the one part of it drawn as an address rather than as
// text, so it is the one part klyft checks before drawing.
//
// Not a hole: getting a crafted row into that storage needs same-origin control
// of the browser already. It is that klyft should not present a link it did not
// write as its own record of what happened.
func TestThePanelOnlyLinksWhereKlyftWrites(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	body := postPanel(t, s, `[
	  {"id":"a1","request":"flow","kind":"klyft","done":true,"outcome":"ok",
	   "title":"Mine","result":"/klyfts/flow/result/a1"},
	  {"id":"a2","request":"flow","kind":"klyft","done":true,"outcome":"ok",
	   "title":"Theirs","result":"https://evil.example/x"}
	]`)

	if !strings.Contains(body, `href="/klyfts/flow/result/a1"`) {
		t.Errorf("klyft's own result link was dropped:\n%s", body)
	}
	// Only as an address. The history field echoes the row back for the browser
	// to store again, which is its own data and stays exactly as it sent it.
	if strings.Contains(body, `href="https://evil.example/x"`) {
		t.Errorf("the panel drew a link the browser supplied:\n%s", body)
	}
}

// A run the browser remembers starting and the server has no record of is the
// case the whole merge exists for. It cannot be reported as finished, because
// klyft does not know that, and it must stop claiming to be running, because a
// spinner that never resolves invites someone to keep waiting for it.
func TestARunTheServerForgotIsLostRatherThanRunning(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	history := `[{"id":"gone","request":"deploy","kind":"request","done":false,"outcome":"running"}]`
	body := postPanel(t, s, history)

	if !strings.Contains(body, web.LostMessage) {
		t.Error("a run the server never knew about is still reported as running")
	}
	if !strings.Contains(body, ">"+web.OutcomeLost+"<") {
		t.Errorf("the row does not say it was lost:\n%s", body)
	}
	// Lost is not a failure. klyft cannot say the work went wrong, only that it
	// stopped being able to say anything.
	if strings.Contains(body, web.BadgeBad) {
		t.Error("a lost run is drawn as a failure")
	}
}

// A finished run the browser stored is redrawn from what it stored, because the
// server drops one after its TTL and this is the only remaining copy.
func TestAFinishedRunSurvivesOnlyInThePostedHistory(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	history := `[{"id":"old","request":"deploy","kind":"request","title":"Deploy web",
	              "done":true,"outcome":"ok","elapsed":"4.2s"}]`
	body := postPanel(t, s, history)

	for _, want := range []string{"Deploy web", "4.2s"} {
		if !strings.Contains(body, want) {
			t.Errorf("the stored run lost %q on the way through", want)
		}
	}
	if strings.Contains(body, web.LostMessage) {
		t.Error("a run that finished before the server forgot it was marked lost")
	}
}

// The server watched the work, so where both have a run its answer is the one
// that counts.
func TestTheServersOwnRecordWinsOverTheStoredCopy(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := post(t, s, "/actions/read", nil, unlocked())
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatalf("the action did not answer with a run: %v", err)
	}
	awaitRun(t, s, started.ID)

	// The browser's copy is from the moment it fired, before any outcome.
	history := `[{"id":"` + started.ID + `","request":"read","kind":"request",
	              "done":false,"outcome":"running"}]`
	body := postPanel(t, s, history)

	if strings.Contains(body, web.LostMessage) {
		t.Error("a run the server still holds was reported lost")
	}
	if !strings.Contains(body, ">ok<") {
		t.Errorf("the stale stored outcome was drawn instead of the server's:\n%s", body)
	}
	// Nothing is running, so the panel must not ask again: a redraw that always
	// re-armed would be a background job, which klyft does not have.
	if strings.Contains(body, "hx-trigger=\"klyft:refresh, load delay") {
		t.Error("the panel kept polling with nothing left to poll for")
	}
}

// The panel answers about the ids it was handed and no others.
//
// A run id is the capability: it is 128 bits, whoever holds it may fetch the
// result, and that is why the run routes ask for no credential. A panel that
// listed what the server held would hand those ids to anyone who can reach the
// port, and with them the run's own [meta] and every route that trusts an id.
func TestThePanelDoesNotHandOutRunsItWasNotAskedAbout(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := post(t, s, "/actions/read", nil, unlocked())
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatalf("the action did not answer with a run: %v", err)
	}
	awaitRun(t, s, started.ID)

	// Another browser, which has never seen that id.
	body := postPanel(t, s, "[]")
	if strings.Contains(body, started.ID) {
		t.Errorf("the panel volunteered a run id nobody asked for:\n%s", body)
	}
	if !strings.Contains(body, "Nothing has run from this browser yet") {
		t.Errorf("an empty history should draw the empty state:\n%s", body)
	}

	// The browser that does hold the id still gets it, which is the whole point
	// of posting the history up.
	mine := postPanel(t, s, `[{"id":"`+started.ID+`","request":"read","kind":"request","done":true,"outcome":"ok"}]`)
	if !strings.Contains(mine, started.ID) {
		t.Errorf("a run this browser stored was left out:\n%s", mine)
	}
}

// The field is whatever a browser sends. A history that is not the shape klyft
// expects has to leave the panel drawable rather than take the page down.
func TestARubbishHistoryDrawsAnEmptyPanel(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	for _, history := range []string{
		"not json at all",
		`{"id":"not an array"}`,
		`[{"id":123}]`,
		`[null]`,
		"",
	} {
		body := postPanel(t, s, history)
		if !strings.Contains(body, "data-runpanel-form") {
			t.Errorf("history %q did not draw a panel:\n%s", history, body)
		}
	}
}

// The panel posts under the names the script fills in. See
// TestTheScriptAndTheMarkupUseTheDeclaredNames for the other end.
func TestThePanelPostsUnderTheDeclaredNames(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	body := postPanel(t, s,
		`[{"id":"k1","request":"flow","kind":"klyft","done":true,"outcome":"ok",
		   "steps":[{"request":"write","outcome":"ok"}]}]`)

	for _, want := range []string{
		`name="` + web.HistoryField + `"`,
		`name="` + web.OpenField + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the panel does not post %s:\n%s", want, body)
		}
	}
}

func TestAnExpandedRowStaysExpandedAcrossARedraw(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	history := `[{"id":"k1","request":"flow","kind":"klyft","done":true,"outcome":"ok",
	              "steps":[{"request":"write","outcome":"ok"}]}]`

	if body := postPanel(t, s, history); strings.Contains(body, "checked") {
		t.Error("a row nobody opened was drawn expanded")
	}
	if body := postPanel(t, s, history, "k1"); !strings.Contains(body, "checked") {
		t.Error("an expanded row collapsed on the next redraw")
	}
}

// A stored run carries whatever was in it. It is rendered as markup, so a value
// that looks like markup must arrive as text.
func TestAStoredRunCannotCarryMarkupIntoThePanel(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	history := `[{"id":"x","request":"<script>alert(1)</script>","kind":"request",
	              "done":true,"outcome":"ok"}]`
	body := postPanel(t, s, history)

	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Errorf("a stored value was written into the page as markup:\n%s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Error("the value did not arrive at all, so this proves nothing")
	}
}

// The browser writes rows the server never sees: a request that failed before
// it arrived. Those reach the panel exactly as app.js spelled them, so every
// key storedRun reads has to be a key app.js writes.
//
// Rename json:"done" and a refused request arrives with Done false, which the
// merge rewrites to lost: klyft would say it does not know how the work ended
// when it knows the request never left.
func TestTheScriptWritesTheKeysTheServerReads(t *testing.T) {
	script, err := web.Asset("app.js")
	if err != nil {
		t.Fatalf("reading app.js: %v", err)
	}

	for _, field := range reflect.VisibleFields(reflect.TypeOf(storedRun{})) {
		tag, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if tag == "" || tag == "-" {
			continue
		}
		// The server's own shape, none of which the browser ever authors: a
		// klyft's steps, a request's details, the result link and the [meta]
		// title all arrive already merged.
		if tag == "steps" || tag == "details" || tag == "result" || tag == "title" {
			continue
		}
		if !strings.Contains(string(script), tag+":") {
			t.Errorf("app.js writes no %q, so a locally recorded run loses it", tag)
		}
	}
}
