package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/run"
)

// metaFixture is the base instance with a klyft that describes its own result.
func metaFixture() map[string]string {
	files := fixture()
	files["requests/write.toml"] = `
[input]
target = { required = true }

[send]
method = "POST"
path = "/touch/{{ target }}"

[output]
touched = "wrote-{{ response.data[0].id }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
title = "Pick"
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"

[meta]
title = "Touched {{ target }}"
Target = "{{ target }}"
Result = "{{ touched }}"
`
	return files
}

func submitFlow(t *testing.T, s *Server, target string) string {
	t.Helper()

	w := submitSteps(t, s, "/klyfts/flow",
		url.Values{formField(0, "target"): {target}}, 0)
	if w.Code != http.StatusOK {
		t.Fatalf("submit: got %d", w.Code)
	}
	return awaitSubmit(t, s, w)
}

// echoUpstream hands the caller's own Authorization header back in the body.
// That is how a credential reaches an expression that never named one, and it
// is the case the load-time refusal cannot see.
func echoUpstream(t *testing.T) *upstream {
	t.Helper()

	up := &upstream{}
	up.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up.mu.Lock()
		up.paths = append(up.paths, r.URL.Path)
		up.mu.Unlock()

		// The token in a value and again as a key. A decoded body is whatever
		// the upstream sent, and a key is a place the scrub has to reach too.
		auth := r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		//nolint:errcheck // nothing consumes a failed write in a test handler
		w.Write([]byte(`{"data":{"auth":"` + auth + `","` + auth + `":"keyed"}}`))
	}))
	t.Cleanup(up.Close)
	return up
}

// A klyft's meta may not name a credential, and load refuses one that does. It
// cannot refuse a token the upstream handed back, which arrives through an
// ordinary request output. The run's title is kept in the browser's storage, so
// an unscrubbed one puts the token on disk for longer than the run.
func TestAKlyftsTitleIsScrubbedLikeEverythingElseItRecords(t *testing.T) {
	up := echoUpstream(t)

	files := fixture()
	files["requests/whoami.toml"] = `
[send]
path = "/echo"

[output]
who = "{{ response.data.auth }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[request]]
use = "whoami"

[[step]]
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"

[meta]
title = "as {{ who }}"
Who = "{{ who }}"
`
	s := newServer(t, up, files)

	rec, ok := s.runs.Get(submitFlow(t, s, "web-01"))
	if !ok {
		t.Fatal("the run was not recorded")
	}

	// The expression rendered at all, or this would pass by saying nothing.
	if !strings.Contains(rec.Title, "as ") {
		t.Fatalf("the title did not render: %q", rec.Title)
	}
	if strings.Contains(rec.Title, suppliedToken) {
		t.Errorf("the run title carries the credential: %q", rec.Title)
	}
	for _, d := range rec.Details {
		if strings.Contains(d.Value, suppliedToken) {
			t.Errorf("meta %q carries the credential: %q", d.Name, d.Value)
		}
	}
}

func TestAKlyftsResultScreenShowsWhatItsMetaDeclared(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, metaFixture())

	id := submitFlow(t, s, "web-01")

	w := get(t, s, "/klyfts/flow/result/"+id, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("result: got %d", w.Code)
	}
	body := w.Body.String()

	// The title, from the steps.
	if !strings.Contains(body, "Touched web-01") {
		t.Error("the result screen does not carry the title meta rendered")
	}
	// A pair naming a submit's output, which is the half that can only be
	// known after the submit ran.
	for _, want := range []string{"Target", "web-01", "Result", "wrote-a"} {
		if !strings.Contains(body, want) {
			t.Errorf("the result screen is missing %q", want)
		}
	}
}

func TestAResultWithNoTitleOfItsOwnDoesNotRepeatTheChrome(t *testing.T) {
	up := newUpstream(t)

	files := metaFixture()
	// The same klyft, with the meta title taken out and the pairs left.
	files["klyfts/flow.toml"] = strings.ReplaceAll(files["klyfts/flow.toml"],
		"title = \"Touched {{ target }}\"\n", "")
	s := newServer(t, up, files)

	body := get(t, s, "/klyfts/flow/result/"+submitFlow(t, s, "web-01"), unlocked()).Body.String()

	if n := strings.Count(body, ">Flow<"); n != 1 {
		t.Errorf("the klyft's name appears %d times in the chrome and heading, want 1", n)
	}
}

// A submit can be turned off at the call site or on the request itself, and a
// run cannot report a different verdict depending on which the author chose.
// Skipping is not a verdict on the chain: everything that ran, worked.
func TestASkippedSubmitDoesNotDecideTheRunsOutcome(t *testing.T) {
	up := newUpstream(t)

	files := metaFixture()
	files["requests/off.toml"] = `
disabled = "{{ true }}"

[send]
method = "POST"
path = "/off"
`
	// The same flow twice, differing only in where disabled is written.
	base := `
title = "Flow"

[[step]]
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`
	files["klyfts/flow.toml"] = base + `
[[submit]]
use = "off"
`
	files["klyfts/atsite.toml"] = base + `
[[submit]]
use = "write"
disabled = "{{ true }}"

[submit.input]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	onRequest, _ := s.runs.Get(submitFlow(t, s, "web-01"))

	w := submitSteps(t, s, "/klyfts/atsite",
		url.Values{formField(0, "target"): {"web-01"}}, 0)
	atSite, _ := s.runs.Get(awaitSubmit(t, s, w))

	if onRequest.Outcome != atSite.Outcome {
		t.Errorf("disabled on the request reports %q, at the call site %q",
			onRequest.Outcome, atSite.Outcome)
	}
	if onRequest.Outcome != string(run.OutcomeOK) {
		t.Errorf("every submit that ran succeeded, but the run reports %q", onRequest.Outcome)
	}
}

// A failed run still has facts from its steps, so the screen is not empty and
// the badge is the only sign anything went wrong. What ran is collapsed, so
// without the reason spelled out the screen reads as a success.
func TestAFailedResultSaysWhyAndNotJustThatItFailed(t *testing.T) {
	up := newUpstream(t)

	files := metaFixture()
	files["requests/write.toml"] = `
[input]
target = { required = true }

[send]
method = "POST"
path = "/touch/{{ target }}"
[response]
success = "{{ false }}"
error = "{{ 'the upstream refused it' }}"

[output]
touched = "wrote-{{ response.data[0].id }}"
`
	s := newServer(t, up, files)

	id := submitFlow(t, s, "web-01")

	w := get(t, s, "/klyfts/flow/result/"+id, unlocked())
	body := w.Body.String()

	if !strings.Contains(body, "web-01") {
		t.Fatal("the failed run lost the facts its steps had already collected")
	}
	if !strings.Contains(body, "the upstream refused it") {
		t.Error("the result screen shows a failure without saying what failed")
	}
	if !strings.Contains(body, "left in place") {
		t.Error("the result screen does not say what happened to the work already done")
	}
}

func TestTheResultButtonAppearsOnlyOnceTheRunIsDone(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, metaFixture())

	id := submitFlow(t, s, "web-01")

	w := get(t, s, "/klyfts/flow/run/"+id, unlocked())
	if !strings.Contains(w.Body.String(), "/klyfts/flow/result/"+id) {
		t.Error("a finished run does not offer its result")
	}

	// A run this server never started: klyftRun finds nothing, and it is that,
	// not the outcome, that withholds the button.
	w = get(t, s, "/klyfts/flow/run/nosuchrun", unlocked())
	if strings.Contains(w.Body.String(), "/klyfts/flow/result/") {
		t.Error("a run with no result offers one anyway")
	}
}

// A klyft that declared no meta has nothing to show, so the flow ends on the
// run screen rather than sending someone to an empty page.
func TestAKlyftWithoutMetaOffersNoResult(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	id := submitFlow(t, s, "web-01")

	w := get(t, s, "/klyfts/flow/run/"+id, unlocked())
	if strings.Contains(w.Body.String(), "/result/") {
		t.Error("a klyft with no meta offers a result screen")
	}
}

// The icon appears on a klyft row that has meta, and nowhere else.
func TestOnlyAKlyftWithMetaCarriesAResultHrefInItsPoll(t *testing.T) {
	up := newUpstream(t)

	files := metaFixture()
	files["klyfts/plain.toml"] = `
title = "Plain"

[[step]]
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	want := "/klyfts/flow/result/"

	// Asked through the panel, which is the only thing that draws the link.
	id := submitFlow(t, s, "web-01")
	if body := panelFor(t, s, id, KindKlyft); !strings.Contains(body, want) {
		t.Errorf("a klyft with meta offers no result href: %s", body)
	}

	// Same shape, no meta block.
	w := submitSteps(t, s, "/klyfts/plain",
		url.Values{formField(0, "target"): {"web-01"}}, 0)
	plain := awaitSubmit(t, s, w)
	if body := panelFor(t, s, plain, KindKlyft); strings.Contains(body, "/result/") {
		t.Errorf("a klyft with no meta offers a result href: %s", body)
	}

	// A single request is not a klyft and has no result screen at all.
	w = post(t, s, "/actions/write?target=web-01", nil, unlocked())
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatalf("the action did not answer with a run: %v", err)
	}
	awaitRun(t, s, started.ID)
	if body := panelFor(t, s, started.ID, KindRequest); strings.Contains(body, "/result/") {
		t.Errorf("a request run offers a result href: %s", body)
	}
}

// panelFor draws the panel for one run, the way a browser holding that id does.
func panelFor(t *testing.T, s *Server, id, kind string) string {
	t.Helper()
	return postPanel(t, s,
		`[{"id":"`+id+`","request":"flow","kind":"`+kind+`","done":true,"outcome":"ok"}]`)
}

// The id is the capability, so this is not about privacy. It is about the page
// not stating something false: another klyft's run under this klyft's title.
func TestTheResultScreenRefusesARunFromSomewhereElse(t *testing.T) {
	up := newUpstream(t)

	files := metaFixture()
	files["klyfts/other.toml"] = `
title = "Other"

[[step]]
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	id := submitFlow(t, s, "web-01")

	w := get(t, s, "/klyfts/other/result/"+id, unlocked())
	if w.Code != http.StatusNotFound {
		t.Errorf("another klyft's run rendered as this one's result: got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "web-01") {
		t.Error("the refused page still printed the other run's values")
	}
}

func TestAResultAskedForBeforeItExistsGoesToTheRunPage(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, metaFixture())

	// Registered directly rather than by submitting, so the test does not race
	// a real run to reach it before it finishes.
	s.runs.StartKlyft("stillgoing", s.conf().Klyft["flow"], "")

	w := get(t, s, "/klyfts/flow/result/stillgoing", unlocked())
	if w.Code != http.StatusSeeOther {
		t.Fatalf("a running klyft's result: got %d, want a redirect", w.Code)
	}
	if got := w.Header().Get("Location"); got != "/klyfts/flow/run/stillgoing" {
		t.Errorf("redirected to %q, want the run page", got)
	}
}

func TestAnExpiredResultSaysSoRatherThanRenderingEmpty(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, metaFixture())

	w := get(t, s, "/klyfts/flow/result/nosuchrun", unlocked())
	if w.Code != http.StatusNotFound {
		t.Errorf("an unknown run: got %d, want 404", w.Code)
	}
	if !strings.Contains(w.Body.String(), "This run is gone") {
		t.Error("an unknown run does not say what happened to it")
	}
}

// A form and a request resolve the same [input] declaration through two
// separate functions, resolveStepInput and Builder.resolveInput, whose comments
// say they answer in the same order. Nothing checked that they do.
//
// The declaration is the contract that makes a unit portable, so the two paths
// agreeing is the contract holding. This fails if either drifts.
func TestAFormAndARequestAnswerTheSameInputTheSameWay(t *testing.T) {
	t.Setenv("KLYFT_PROBE_VALUE", "from-env")

	for _, tc := range []struct {
		name, decl, want string
	}{
		{"a default", `{ default = "from-default" }`, "from-default"},
		{"an env variable", `{ env = "KLYFT_PROBE_VALUE" }`, "from-env"},
		{
			"a default behind an unset variable",
			`{ env = "KLYFT_PROBE_UNSET", default = "from-default" }`,
			"from-default",
		},
		{"env wins over a default", `{ env = "KLYFT_PROBE_VALUE", default = "from-default" }`, "from-env"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t)

			files := fixture()
			files["forms/probe.toml"] = "[input]\nx = " + tc.decl + `

[[element]]
name = "shown"
type = "text"
label = "Shown"
default = "{{ x }}"

[output]
shown = "{{ shown }}"
`
			files["requests/probe.toml"] = "[input]\nx = " + tc.decl + `

[send]
method = "POST"
path = "/probe/{{ x }}"
`
			files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
form = "probe"

[[submit]]
use = "probe"
`
			s := newServer(t, up, files)

			// The form's side: what the step draws into the control.
			page := get(t, s, "/klyfts/flow", unlocked()).Body.String()
			if !strings.Contains(page, `value="`+tc.want+`"`) {
				t.Errorf("the form answered with something other than %q", tc.want)
			}

			// The request's side: what actually went on the wire.
			values := url.Values{formField(0, "shown"): {"ignored"}}
			carryDisplay(page, values)
			nextStep(t, s, "/klyfts/flow", values, unlocked())
			w := post(t, s, "/klyfts/flow/submit", values, unlocked())
			awaitSubmit(t, s, w)

			if !slices.Contains(up.calls(), "/probe/"+tc.want) {
				t.Errorf("the request asked for %v, want /probe/%s", up.calls(), tc.want)
			}
		})
	}
}

// Sharing the exit links between the two screens carried the emphasis along
// with the wording: Run another had been the primary action on a finished run,
// and became quiet. On a klyft with a result that is right, because See results
// takes the primary slot. On one without, it left the flow ending with nothing
// to press.
func TestAFinishedRunWithNoResultStillOffersAPrimaryAction(t *testing.T) {
	up := newUpstream(t)
	repeatIsPrimary := func(t *testing.T, body string) bool {
		t.Helper()
		before, _, found := strings.Cut(body, ">Run another<")
		start := strings.LastIndex(before, "<a ")
		if !found || start < 0 {
			t.Fatal("missing Run another link")
		}
		return strings.Contains(before[start:], "k-btn-primary")
	}

	t.Run("no result to go to", func(t *testing.T) {
		s := newServer(t, up, fixture())
		body := get(t, s, "/klyfts/flow/run/"+submitFlow(t, s, "web-01"), unlocked()).Body.String()
		if !repeatIsPrimary(t, body) {
			t.Error("the flow ends with no primary action")
		}
	})

	t.Run("a result to go to", func(t *testing.T) {
		s := newServer(t, up, metaFixture())
		body := get(t, s, "/klyfts/flow/run/"+submitFlow(t, s, "web-01"), unlocked()).Body.String()
		if repeatIsPrimary(t, body) {
			t.Error("two primary actions: Run another competes with See results")
		}
	})

	t.Run("the result screen itself", func(t *testing.T) {
		s := newServer(t, up, metaFixture())
		body := get(t, s, "/klyfts/flow/result/"+submitFlow(t, s, "web-01"), unlocked()).Body.String()
		if repeatIsPrimary(t, body) {
			t.Error("the end of the flow invites a one-click repeat of a write")
		}
	})
}

// A post klyft will not read is refused, on both klyft screens.
//
// A klyft keeps no session: every answer collected so far travels in each post.
// So a body over the limit is not an empty form, it is all of them, and the
// submit screen is the one place a klyft writes. Reading none of it and going
// ahead would fire the write with nothing in it.
func TestAnOversizedKlyftPostIsRefusedRatherThanEmptied(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	big := url.Values{formField(0, "target"): {strings.Repeat("x", maxFormBytes+1)}}

	for _, c := range []struct{ what, path string }{
		{"a step", "/klyfts/flow"},
		{"the submit", "/klyfts/flow/submit"},
	} {
		w := post(t, s, c.path, big, unlocked())
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s answered %d, want %d, so the answers were dropped silently",
				c.what, w.Code, http.StatusRequestEntityTooLarge)
		}
	}

	// The point of refusing the submit: nothing was started.
	if calls := up.calls(); len(calls) != 0 {
		t.Errorf("the submit fired %v on answers klyft never read", calls)
	}
}

func TestSkippedStepsKeepAvailableTitlesWithoutSending(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
[[step]]
form = "pick"

[[submit]]
use = "migrate"
disabled = "{{ true }}"
[submit.input]
environment = "{{ target }}"

[[submit]]
use = "migrate"
[submit.input]
environment = "{{ target }}"

[[submit]]
use = "after"
disabled = "{{ true }}"

[[submit]]
use = "cleanup"
disabled = "{{ true }}"
[submit.input]
location = "{{ '' }}"
`
	files["requests/migrate.toml"] = `
disabled = "{{ environment == 'staging' }}"
[input]
environment = { required = true }
[send]
path = "/migrate"
[meta]
title = "Migrations on {{ environment }}"
Target = "{{ environment }}"
`
	files["requests/after.toml"] = `
[send]
path = "/after"
[meta]
title = "Finished {{ response.data[0].id }}"
`
	files["requests/cleanup.toml"] = `
[input]
location = { required = true }
[send]
path = "/cleanup"
[meta]
title = "Cleanup"
`
	up := newUpstream(t)
	s := newServer(t, up, files)
	rec, ok := s.runs.Get(submitFlow(t, s, "staging"))
	if !ok || len(rec.Steps) != 4 {
		t.Fatalf("expected all four skipped steps to be recorded, got %#v", rec)
	}
	for i, want := range []string{"Migrations on staging", "Migrations on staging", "", "Cleanup"} {
		step := rec.Steps[i]
		if step.Title != want || step.Outcome != string(run.OutcomeSkipped) || len(step.Details) != 0 {
			t.Errorf("step %d should be skipped with title %q and no results, got %#v", i, want, step)
		}
		reason := "This step was disabled for this run."
		if i == 1 {
			reason = "This request was disabled for this run."
		}
		if step.Message != reason {
			t.Errorf("step %d reason = %q, want %q", i, step.Message, reason)
		}
	}
	if calls := up.calls(); len(calls) != 0 {
		t.Errorf("naming skipped steps sent %v", calls)
	}
}

func TestPollOnlyReplacesStepsUntilDone(t *testing.T) {
	s := newServer(t, newUpstream(t), metaFixture())
	s.runs.StartKlyft("running", s.conf().Klyft["flow"], "")
	poll := func() *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/klyfts/flow/run/running", nil)
		r.Host = localHost
		r.Header.Set("HX-Trigger", "run-steps")
		r.AddCookie(unlocked())
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	w := poll()
	if w.Header().Get("HX-Retarget") != "#run-steps" || w.Header().Get("HX-Reselect") != "#run-steps" {
		t.Error("poll would replace the spinning indicator")
	}
	_, steps, found := strings.Cut(w.Body.String(), `id="run-steps"`)
	steps, _, _ = strings.Cut(steps, "</ol>")
	if !found || !strings.Contains(steps, `hx-get="/klyfts/flow/run/running"`) || strings.Contains(steps, ">Running<") {
		t.Error("step list must rearm polling without the Running heading")
	}
	s.runs.FinishKlyft("running", &run.Result{Outcome: run.OutcomeOK}, nil)
	w = poll()
	if w.Header().Get("HX-Retarget") != "" || w.Header().Get("HX-Reselect") != "" || !strings.Contains(w.Body.String(), ">Done<") {
		t.Error("completion must replace the entire progress view")
	}
}
