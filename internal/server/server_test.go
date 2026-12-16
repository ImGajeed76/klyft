package server

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/web"
)

// A locked instance must refuse every surface that can reach the upstream. The
// call count is asserted too, because refusing after the call went out still
// leaks.
//
// Deliberately not every route: the favicon, the theme cookie and the two run
// endpoints serve while locked. A run id is the capability to read that run,
// and an icon that only appears after unlocking looks like a broken instance.
func TestLockedInstanceServesNothingAndCallsNothing(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	for _, probe := range []struct {
		method, path string
		wantStatus   int
		// wantLocation matters because the index redirects either way: to the
		// unlock screen when locked, and to the first sidebar entry when not.
		// Only the destination tells those apart.
		wantLocation string
	}{
		{http.MethodGet, "/", http.StatusSeeOther, "/unlock"},
		{http.MethodGet, "/views/dash", http.StatusSeeOther, "/unlock"},
		{http.MethodGet, "/klyfts/flow", http.StatusSeeOther, "/unlock"},
		{http.MethodPost, "/klyfts/flow/submit", http.StatusUnauthorized, ""},
		{http.MethodPost, "/actions/read", http.StatusUnauthorized, ""},
	} {
		var w *httptest.ResponseRecorder
		if probe.method == http.MethodGet {
			w = get(t, s, probe.path)
		} else {
			w = post(t, s, probe.path, nil)
		}
		if w.Code != probe.wantStatus {
			t.Errorf("%s %s: got %d, want %d", probe.method, probe.path, w.Code, probe.wantStatus)
		}
		if got := w.Header().Get("Location"); got != probe.wantLocation {
			t.Errorf("%s %s: sent to %q, want %q", probe.method, probe.path, got, probe.wantLocation)
		}
	}

	if calls := up.calls(); len(calls) != 0 {
		t.Errorf("a locked instance reached the upstream: %v", calls)
	}
}

// The cookie flags are the whole protection for a token klyft was handed.
func TestUnlockStoresACredentialPageScriptCannotRead(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := post(t, s, "/unlock", url.Values{"token": {suppliedToken}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("unlock: got %d, want %d", w.Code, http.StatusSeeOther)
	}

	cookies := w.Result().Cookies()
	var got *http.Cookie
	for _, c := range cookies {
		if c.Name == credentialCookiePrefix+"token" {
			got = c
		}
	}
	if got == nil {
		t.Fatalf("no credential cookie was set, got %v", cookies)
	}
	if got.Value != suppliedToken {
		t.Errorf("value: got %q", got.Value)
	}
	if !got.HttpOnly {
		t.Error("the cookie is readable by page JavaScript")
	}
	if got.SameSite != http.SameSiteStrictMode {
		t.Errorf("SameSite: got %v, want Strict", got.SameSite)
	}
}

// An empty field must not be stored as a credential.
func TestUnlockRefusesAnEmptyField(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := post(t, s, "/unlock", url.Values{"token": {""}})
	if w.Code != http.StatusBadRequest {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusBadRequest)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == credentialCookiePrefix+"token" && c.Value != "" {
			t.Errorf("an empty submission stored a credential: %q", c.Value)
		}
	}
}

func TestForgetExpiresTheCredential(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := post(t, s, "/forget", nil, unlocked())
	if w.Code != http.StatusSeeOther {
		t.Fatalf("forget: got %d, want %d", w.Code, http.StatusSeeOther)
	}

	for _, c := range w.Result().Cookies() {
		if c.Name != credentialCookiePrefix+"token" {
			continue
		}
		if c.Value != "" || c.MaxAge >= 0 {
			t.Errorf("the credential was not expired: value %q, MaxAge %d", c.Value, c.MaxAge)
		}
		return
	}
	t.Error("forget cleared nothing")
}

// An unlocked instance actually works, and the credential reaches the upstream
// wrapped the way the config asked. The refusal tests would all pass on a
// server that refuses everything, so this is what rules that out.
func TestUnlockedInstanceCallsTheUpstreamWithTheCredential(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := get(t, s, "/views/dash", unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("view: got %d", w.Code)
	}
	if calls := up.calls(); len(calls) != 1 || calls[0] != "/items" {
		t.Fatalf("upstream calls: got %v, want [/items]", calls)
	}
	if got, want := up.lastAuth(), "Bearer "+suppliedToken; got != want {
		t.Errorf("Authorization: got %q, want %q", got, want)
	}
	// The fake returns two items, so a stat rendering 2 proves the whole chain
	// ran rather than the page merely being served.
	if body := w.Body.String(); !strings.Contains(body, ">2<") {
		t.Error("the view did not render the request's output")
	}
}

// Submitting without walking the flow must not work. Any caller can post
// straight to submit, so the check runs there rather than relying on the steps.
func TestSubmitRefusesAnIncompleteFlow(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := post(t, s, "/klyfts/flow/submit", nil, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("submit: got %d, want the step re-rendered", w.Code)
	}
	if calls := up.calls(); len(calls) != 0 {
		t.Errorf("an incomplete flow still wrote upstream: %v", calls)
	}
	if body := w.Body.String(); !strings.Contains(body, "is required") {
		t.Error("the re-rendered step does not say what is missing")
	}
}

// _step says where the browser is, and the browser posts it. Honouring one in
// the query lets a link name any step, and a step is where a klyft's blocks
// have already run: the blocks before step 2 run to draw it, so an address
// anyone can put in a page reaches work the flow says is two answers away.
func TestAStepInTheQueryDoesNotSkipTheFlow(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
title = "Pick"
form = "pick"

[[request]]
use = "write"

[request.input]
target = "{{ target }}"

[[step]]
title = "Confirm"
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`

	s := newServer(t, up, files)

	w := get(t, s, "/klyfts/flow?_step=1&target=EVIL", unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("got %d", w.Code)
	}
	if calls := up.calls(); len(calls) != 0 {
		t.Errorf("a step named in the query ran the blocks before it: %v", calls)
	}
}

// A config that says "not this one" and is ignored is the worst shape a klyft
// bug takes: behaviour written in a file that verifies clean, and never happens.
func TestDisabledCallSiteDoesNotRun(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"
disabled = "{{ true }}"

[[widget]]
type = "text"
label = "Items"
value = "nothing to see"
`
	s := newServer(t, up, files)

	if w := get(t, s, "/views/dash", unlocked()); w.Code != http.StatusOK {
		t.Fatalf("view: got %d", w.Code)
	}
	if calls := up.calls(); len(calls) != 0 {
		t.Errorf("a disabled request still ran: %v", calls)
	}
}

// The same expression the other way, so the test above cannot pass on a view
// whose requests never run at all.
func TestEnabledCallSiteStillRuns(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"
disabled = "{{ false }}"

[[widget]]
type = "stat"
label = "Items"
value = "{{ len(items) }}"
`
	s := newServer(t, up, files)

	if w := get(t, s, "/views/dash", unlocked()); w.Code != http.StatusOK {
		t.Fatalf("view: got %d", w.Code)
	}
	if calls := up.calls(); len(calls) != 1 {
		t.Errorf("upstream calls: got %v, want one", calls)
	}
}

// A disabled submit is the case with teeth, because submit is the only place a
// klyft writes. It is reported as skipped rather than dropped: the plan named
// it, so a reader who saw it listed is owed an answer.
func TestDisabledSubmitDoesNotWrite(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
title = "Pick"
form = "pick"

[[submit]]
use = "write"
disabled = "{{ target == 'skip' }}"

[submit.input]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	w := submitSteps(t, s, "/klyfts/flow", url.Values{formField(0, "target"): {"skip"}}, 0)
	if w.Code != http.StatusOK {
		t.Fatalf("submit: got %d", w.Code)
	}
	awaitSubmit(t, s, w)
	if calls := up.calls(); len(calls) != 0 {
		t.Errorf("a disabled submit still wrote upstream: %v", calls)
	}
}

// A browser posts a toggle as text, so without the type crossing with it
// `{{ !start_now }}` fails on a string and the submit runs anyway.
func TestAToggleCanDisableASubmit(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
name = "target"
type = "text"
label = "Target"

required = true

[[element]]
name = "start_now"
type = "toggle"
label = "Start after creating"

[output]
target = "{{ target }}"
start_now = "{{ start_now }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
title = "Pick"
form = "pick"

[[submit]]
use = "write"
disabled = "{{ !start_now }}"

[submit.input]
target = "{{ target }}"
`

	for _, tc := range []struct {
		name  string
		on    string
		calls int
	}{
		{"toggle off, submit skipped", web.ToggleOff, 0},
		{"toggle on, submit runs", web.ToggleOn, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t)
			s := newServer(t, up, files)

			w := submitSteps(t, s, "/klyfts/flow",
				url.Values{formField(0, "target"): {"web-01"}, formField(0, "start_now"): {tc.on}}, 0)
			if w.Code != http.StatusOK {
				t.Fatalf("submit: got %d", w.Code)
			}
			awaitSubmit(t, s, w)
			if got := len(up.calls()); got != tc.calls {
				t.Errorf("upstream calls: got %d %v, want %d", got, up.calls(), tc.calls)
			}
		})
	}
}

// With env-sourced credentials nothing is asked of a visitor, so every request
// looks unlocked and SameSite=Strict protects nothing. Any page the operator
// browses could otherwise post here and spend the process token.
func TestACrossSiteActionIsRefused(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyft.toml"] = `
title = "Test"

[api]
base_url = "UPSTREAM_URL"

[[credential]]
name = "token"
env = "KLYFT_TEST_TOKEN"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.token }}"

[[sidebar]]
name = "Dash"
view = "dash"
`
	s := newServer(t, up, files)

	for _, tc := range []struct {
		name       string
		header     string
		value      string
		wantStatus int
	}{
		{"cross-site is refused", "Sec-Fetch-Site", "cross-site", http.StatusForbidden},
		{"a sibling subdomain is refused", "Sec-Fetch-Site", "same-site", http.StatusForbidden},
		{"a mismatched origin is refused", "Origin", "https://evil.example", http.StatusForbidden},
		{"the page's own post is allowed", "Sec-Fetch-Site", "same-origin", http.StatusAccepted},
		{"a typed address is allowed", "Sec-Fetch-Site", "none", http.StatusAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(
				t.Context(), http.MethodPost, "/actions/read", nil)
			r.Host = localHost
			r.Header.Set(tc.header, tc.value)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)

			if w.Code != tc.wantStatus {
				t.Errorf("got %d, want %d", w.Code, tc.wantStatus)
			}
		})
	}
}

// Drawing a view or a step runs the config's request blocks, and klyft cannot
// tell a read from a write. So a GET is as good as a POST to another page: an
// image tag pointed at a klyft fires its blocks with values from the query, no
// click and nothing to see. A shared link still has to work, so the test is the
// difference between a navigation and a subresource.
func TestACrossSiteSubresourceCannotDrawAPage(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	for _, tc := range []struct {
		name             string
		site, mode, dest string
		wantStatus       int
		wantUpstream     bool
	}{
		{"an image on a page you visited", "cross-site", "no-cors", "image", http.StatusForbidden, false},
		{"a script tag", "cross-site", "no-cors", "script", http.StatusForbidden, false},
		{"an iframe", "cross-site", "navigate", "iframe", http.StatusForbidden, false},
		{"a sibling subdomain fetching it", "same-site", "cors", "empty", http.StatusForbidden, false},
		{"a link somebody shared", "cross-site", "navigate", "document", http.StatusOK, true},
		{"klyft's own page", "same-origin", "cors", "empty", http.StatusOK, true},
		{"a typed address", "none", "navigate", "document", http.StatusOK, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(up.calls())

			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/views/dash", nil)
			r.Host = localHost
			// Carried deliberately. A Strict cookie would not ride a real
			// cross-site request, but what is under test is the middleware's
			// decision, not the cookie policy, and an instance reading its
			// credentials from `env` has no cookie to withhold.
			r.AddCookie(unlocked())
			r.Header.Set("Sec-Fetch-Site", tc.site)
			r.Header.Set("Sec-Fetch-Mode", tc.mode)
			r.Header.Set("Sec-Fetch-Dest", tc.dest)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)

			if w.Code != tc.wantStatus {
				t.Errorf("got %d, want %d", w.Code, tc.wantStatus)
			}
			// The status alone would pass if klyft refused after running the
			// blocks, which is the half that actually matters.
			if reached := len(up.calls()) > before; reached != tc.wantUpstream {
				t.Errorf("reached the upstream = %v, want %v", reached, tc.wantUpstream)
			}
		})
	}
}

// A prefetch sends exactly the headers a real navigation does, so the exception
// for "a person following a link" readmits the thing it excludes unless the
// speculation header is read. A page can list a klyft in its speculation rules
// and have the browser draw it with no click and nothing on screen.
func TestASpeculativeNavigationIsNotAPerson(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	for _, tc := range []struct {
		name, header, value string
		wantStatus          int
		wantUpstream        bool
	}{
		{"a prefetch", "Sec-Purpose", "prefetch", http.StatusForbidden, false},
		{"a prerender", "Sec-Purpose", "prerender", http.StatusForbidden, false},
		{"a word klyft has not heard of", "Sec-Purpose", "whatever", http.StatusForbidden, false},
		{"the header Chrome sent before", "Purpose", "prefetch", http.StatusForbidden, false},
		{"a person, same headers otherwise", "", "", http.StatusOK, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(up.calls())

			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/views/dash", nil)
			r.Host = localHost
			r.AddCookie(unlocked())
			r.Header.Set("Sec-Fetch-Site", "cross-site")
			r.Header.Set("Sec-Fetch-Mode", fetchNavigate)
			r.Header.Set("Sec-Fetch-Dest", fetchDocument)
			if tc.header != "" {
				r.Header.Set(tc.header, tc.value)
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)

			if w.Code != tc.wantStatus {
				t.Errorf("got %d, want %d", w.Code, tc.wantStatus)
			}
			if reached := len(up.calls()) > before; reached != tc.wantUpstream {
				t.Errorf("reached the upstream = %v, want %v", reached, tc.wantUpstream)
			}
		})
	}
}

// A cors-mode request carries Origin whether or not the browser sends
// Sec-Fetch-Site, so taking the absence of one for consent without asking the
// other refuses nothing it could have refused. See pageOnly for what this does
// not reach.
func TestACrossOriginGetWithoutFetchHeadersIsRefused(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	for _, tc := range []struct {
		name, origin string
		wantStatus   int
		wantUpstream bool
	}{
		{"another site's origin", "http://evil.example", http.StatusForbidden, false},
		{"klyft's own origin", "http://" + localHost, http.StatusOK, true},
		{"no origin at all, a scripted client", "", http.StatusOK, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(up.calls())

			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/views/dash", nil)
			r.Host = localHost
			r.AddCookie(unlocked())
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			// No Sec-Fetch-* at all, which is the whole point.
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)

			if w.Code != tc.wantStatus {
				t.Errorf("got %d, want %d", w.Code, tc.wantStatus)
			}
			if reached := len(up.calls()) > before; reached != tc.wantUpstream {
				t.Errorf("reached the upstream = %v, want %v", reached, tc.wantUpstream)
			}
		})
	}
}

// A command-line client sends neither header, and refusing it would break
// anything scripted against a klyft instance.
func TestARequestWithNoBrowserHeadersIsAllowed(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	if w := post(t, s, "/actions/read", nil, unlocked()); w.Code != http.StatusAccepted {
		t.Errorf("got %d, want %d", w.Code, http.StatusAccepted)
	}
}

// A step's wiring is the only way a value reaches its form.
func TestPostedValuesCannotOverrideAStepsWiring(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
name = "renamed"
type = "text"
label = "Renamed"

required = true

[output]
renamed = "{{ renamed }}"
`
	files["forms/second.toml"] = `
[input]
target = {}

[[element]]
name = "confirm"
type = "text"
label = "Confirm"
help = "wired to {{ target }}"

[output]
confirm = "{{ confirm }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
title = "Pick"
form = "pick"

[[step]]
title = "Second"
form = "second"

  [step.input]
  target = "{{ renamed }}"

[[submit]]
use = "write"

[submit.input]
target = "{{ renamed }}"
`
	s := newServer(t, up, files)

	w := post(t, s, "/klyfts/flow", url.Values{
		"_step":                 {"1"},
		formField(0, "renamed"): {"from-the-wiring"},
		// Both shapes a caller could try: the form's own input name, and the
		// wire name a control on this step would have used.
		"target":               {"from-the-browser"},
		formField(1, "target"): {"from-the-browser"},
	}, unlocked())

	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "wired to from-the-wiring") {
		t.Error("the step's wiring did not reach the form")
	}
	// The posted value is still in a hidden input, so assert on the rendered
	// help text rather than the bare value.
	if strings.Contains(body, "wired to from-the-browser") {
		t.Error("a posted value overrode what the step wired")
	}
}

// Validation runs before the swap, so a broken edit leaves the running config
// alone and the server carries on serving it.
func TestReloadRefusesABrokenConfigAndKeepsServing(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	before := s.conf()

	// A view reading a name nothing produces, which the validator rejects.
	broken := filepath.Join(s.root, "views", "dash.toml")
	if err := os.WriteFile(broken, []byte(`
title = "Dash"

[[widget]]
type = "stat"
value = "{{ nothing_produces_this }}"
`), 0o600); err != nil {
		t.Fatalf("editing the fixture: %v", err)
	}

	if err := s.Reload(); err == nil {
		t.Fatal("reload accepted a config the validator rejects")
	}
	if s.conf() != before {
		t.Error("a refused reload replaced the running config")
	}
	if w := get(t, s, "/views/dash", unlocked()); w.Code != http.StatusOK {
		t.Errorf("the server stopped serving after a refused reload: got %d", w.Code)
	}
}

// A sound edit does land, so TestReloadRefusesABrokenConfigAndKeepsServing is
// not just passing because reload never works at all.
func TestReloadInstallsASoundConfig(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	if err := os.WriteFile(filepath.Join(s.root, "views", "dash.toml"), []byte(`
title = "Renamed"

[[widget]]
type = "text"
value = "hello"
`), 0o600); err != nil {
		t.Fatalf("editing the fixture: %v", err)
	}

	if err := s.Reload(); err != nil {
		t.Fatalf("reload refused a sound config: %v", err)
	}
	if got := s.conf().View["dash"].Title; got != "Renamed" {
		t.Errorf("title after reload: got %q, want %q", got, "Renamed")
	}
}

// A column's `visible` has to be read, not merely validated, and both halves of
// it have to go: a header with no cells under it is as wrong as cells with no
// header.
func TestAHiddenColumnDropsItsHeaderAndItsCells(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"

[[widget]]
type = "table"
source = "{{ items }}"

[[widget.column]]
label = "Shown"
value = "{{ row.id }}"

[[widget.column]]
label = "Hidden"
value = "{{ row.id }}-secret"
visible = "{{ false }}"
`
	s := newServer(t, up, files)

	w := get(t, s, "/views/dash", unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("view: got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "Shown") {
		t.Error("the visible column is missing")
	}
	if strings.Contains(body, "Hidden") {
		t.Error("a hidden column still drew its header")
	}
	if strings.Contains(body, "-secret") {
		t.Error("a hidden column still drew its cells")
	}
}

// Pins two things at once: a check reads its own value, and the earlier step's
// output arrives under the name [step.input] wired.
func TestACheckSeesItsOwnValueAndTheStepsBehindIt(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
name = "name"
type = "text"
label = "Name"

required = true

[output]
name = "{{ name }}"
`
	files["forms/second.toml"] = `
[input]
first = {}

[[element]]
name = "again"
type = "text"
label = "Again"

required = true
  [[element.validate]]
  check = "{{ again == first }}"
  message = "Must match the first step"

[output]
again = "{{ again }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
form = "pick"

[[step]]
form = "second"

  [step.input]
  first = "{{ name }}"

[[submit]]
use = "write"

[submit.input]
target = "{{ again }}"
`

	for _, tc := range []struct {
		name  string
		again string
		calls int
	}{
		{"matching passes the check", "web-01", 1},
		{"a mismatch is refused", "other", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t)
			s := newServer(t, up, files)

			w := submitSteps(t, s, "/klyfts/flow",
				url.Values{formField(0, "name"): {"web-01"}, formField(1, "again"): {tc.again}}, 0, 1)
			if w.Code != http.StatusOK {
				t.Fatalf("submit: got %d", w.Code)
			}
			if tc.calls > 0 {
				awaitSubmit(t, s, w)
			}
			if got := len(up.calls()); got != tc.calls {
				t.Errorf("upstream calls: got %d %v, want %d", got, up.calls(), tc.calls)
			}
		})
	}
}

func TestOnlyDeclaredOutputsCrossIntoTheKlyft(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
name = "target"
type = "text"
label = "Target"

required = true

[[element]]
name = "scratch"
type = "text"
label = "Scratch"

[output]
target = "{{ target }}-declared"
`
	s := newServer(t, up, files)

	w := submitSteps(t, s, "/klyfts/flow",
		url.Values{formField(0, "target"): {"web-01"}, formField(0, "scratch"): {"local-only"}}, 0)
	if w.Code != http.StatusOK {
		t.Fatalf("submit: got %d", w.Code)
	}
	awaitSubmit(t, s, w)

	// The output is not the identity, so a klyft passing the raw posted value
	// through would send "web-01" and this would say so.
	if calls := up.calls(); len(calls) != 1 || calls[0] != "/touch/web-01-declared" {
		t.Errorf("upstream calls: got %v, want [/touch/web-01-declared]", calls)
	}
}

// A request block below the step on screen belongs to the steps that follow.
// Running it early fetches on a value nobody has chosen yet, and costs the
// upstream a call on every render.
func TestARequestBelowTheCurrentStepDoesNotRun(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["requests/later.toml"] = `
[send]
path = "/later"

[output]
later = "{{ response.data }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[request]]
use = "read"

[[step]]
form = "pick"

[[request]]
use = "later"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	if w := get(t, s, "/klyfts/flow", unlocked()); w.Code != http.StatusOK {
		t.Fatalf("klyft: got %d", w.Code)
	}
	if calls := up.calls(); len(calls) != 1 || calls[0] != "/items" {
		t.Errorf("rendering step 1: got %v, want only the request above it", calls)
	}

	// Submit is after every step, so by then it is due.
	up2 := newUpstream(t)
	s2 := newServer(t, up2, files)
	w := submitSteps(t, s2, "/klyfts/flow", url.Values{formField(0, "target"): {"a"}}, 0)
	if w.Code != http.StatusOK {
		t.Fatalf("submit: got %d", w.Code)
	}
	awaitSubmit(t, s2, w)
	if !slices.Contains(up2.calls(), "/later") {
		t.Errorf("submit should run it: got %v", up2.calls())
	}
}

// Off and none are answers, so a check on a toggle or a multiselect has to run
// even though the control posts nothing. Skipping on an empty value is right
// for a text box nobody has reached, and wrong for these two.
func TestACheckRunsOnAnOffToggle(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
name = "target"
type = "text"
label = "Target"

required = true

[[element]]
name = "accepted"
type = "toggle"
label = "I accept"

  [[element.validate]]
  check = "{{ accepted }}"
  message = "You have to accept."

[output]
target = "{{ target }}"
`

	for _, tc := range []struct {
		name     string
		accepted []string
		calls    int
	}{
		{"off is refused", nil, 0},
		{"on passes", []string{web.ToggleOn}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t)
			s := newServer(t, up, files)

			form := url.Values{formField(0, "target"): {"web-01"}}
			if tc.accepted != nil {
				form[formField(0, "accepted")] = tc.accepted
			}
			w := submitSteps(t, s, "/klyfts/flow", form, 0)
			if w.Code != http.StatusOK {
				t.Fatalf("submit: got %d", w.Code)
			}
			if tc.calls > 0 {
				awaitSubmit(t, s, w)
			}
			if got := len(up.calls()); got != tc.calls {
				t.Errorf("upstream calls: got %d %v, want %d", got, up.calls(), tc.calls)
			}
		})
	}
}

func TestTheReviewDoesNotShowAHiddenControl(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
name = "mode"
type = "text"
label = "Mode"

required = true

[[element]]
name = "extra"
type = "text"
label = "Extra"
visible = "{{ mode == 'x' }}"

[output]
target = "{{ mode }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	// extra is posted but hidden, so it is not part of what this klyft
	// collected.
	w := post(t, s, "/klyfts/flow",
		url.Values{stepField: {"0", "1"}, formField(0, "mode"): {"y"}, formField(0, "extra"): {"stale"}}, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("review: got %d", w.Code)
	}

	// A hidden input still carries the value, so assert on the review's rows.
	body := w.Body.String()
	if !strings.Contains(body, ">Mode<") {
		t.Fatal("the review did not list the visible control")
	}
	if strings.Contains(body, ">Extra<") {
		t.Error("the review listed a control the form had hidden")
	}
}

// A form is a portable unit, so two of them may both call a field "host".
func TestTwoStepsMayUseTheSameFieldName(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["forms/first.toml"] = `
[[element]]
name = "host"
type = "text"
label = "First host"

[output]
one = "{{ host }}"
`
	files["forms/second.toml"] = `
[[element]]
name = "host"
type = "text"
label = "Second host"

[output]
two = "{{ host }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
form = "first"

[[step]]
form = "second"

[[submit]]
use = "write"

[submit.input]
target = "{{ one }}-{{ two }}"
`
	s := newServer(t, up, files)

	// What the browser posts on the way to the review: the first step's answer
	// as a hidden input, the second step's from its visible control.
	w := post(t, s, "/klyfts/flow",
		url.Values{stepField: {"1", "2"}, formField(0, "host"): {"alpha"}, formField(1, "host"): {"beta"}}, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("review: got %d", w.Code)
	}

	// On the review rows: a hidden input carries both values regardless, so a
	// bare Contains would pass even if both rows showed the same answer.
	body := w.Body.String()
	for want, label := range map[string]string{"alpha": "First host", "beta": "Second host"} {
		if !strings.Contains(body, `>`+want+`</span>`) {
			t.Errorf("the review does not show %q for %q", want, label)
		}
	}
}

func TestAToggleDefaultingToFalseRendersUnchecked(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
name = "start"
type = "toggle"
label = "Start it"
default = "{{ false }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
form = "pick"

[[submit]]
use = "read"
`
	s := newServer(t, up, files)

	w := get(t, s, "/klyfts/flow", unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "checked") {
		t.Error("a toggle defaulting to false is drawn checked")
	}
}

// A three-step flow whose middle step is disabled unless mode is "advanced".
func stepDisabledFixture() map[string]string {
	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
name = "mode"
type = "text"
label = "Mode"

required = true

[output]
mode = "{{ mode }}"
`
	files["forms/extra.toml"] = `
[[element]]
name = "detail"
type = "text"
label = "Detail"

required = true

[output]
detail = "{{ detail }}"
`
	files["forms/last.toml"] = `
[[element]]
name = "note"
type = "text"
label = "Note"

[output]
note = "{{ note }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
form = "pick"

[[step]]
form = "extra"
visible = "{{ mode == 'advanced' }}"

[[step]]
form = "last"

[[submit]]
use = "write"

[submit.input]
target = "{{ mode }}"
`
	return files
}

func TestADisabledStepIsSkippedGoingForward(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, stepDisabledFixture())

	// Next from step 0 asks for step 1, which this answer disables.
	w := post(t, s, "/klyfts/flow",
		url.Values{stepField: {"0", "1"}, formField(0, "mode"): {"simple"}}, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}

	// On the control's id, which only exists where the control is drawn. A
	// label sits on its own line, and a value alone would match a hidden input.
	body := w.Body.String()
	if strings.Contains(body, `id="e-`+formField(1, "detail")+`"`) {
		t.Error("the disabled step was drawn")
	}
	if !strings.Contains(body, `id="e-`+formField(2, "note")+`"`) {
		t.Error("the step after the disabled one was not reached")
	}
}

func TestADisabledStepDoesNotRenumberTheOnesAfterIt(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, stepDisabledFixture())

	w := post(t, s, "/klyfts/flow",
		url.Values{stepField: {"0", "1"}, formField(0, "mode"): {"simple"}}, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	// last is the third declared step, so its control posts under s2_.
	if !strings.Contains(w.Body.String(), `id="e-`+formField(2, "note")+`"`) {
		t.Error("the step after a disabled one was renumbered")
	}
}

// A step nobody can reach must not hold up the flow, or a required field on it
// makes submit permanently refuse.
func TestADisabledStepDoesNotBlockSubmit(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, stepDisabledFixture())

	w := submitSteps(t, s, "/klyfts/flow",
		url.Values{formField(0, "mode"): {"simple"}, formField(2, "note"): {"hi"}}, 0, 2)
	if w.Code != http.StatusOK {
		t.Fatalf("submit: got %d", w.Code)
	}
	awaitSubmit(t, s, w)
	if calls := up.calls(); len(calls) != 1 || calls[0] != "/touch/simple" {
		t.Errorf("upstream calls: got %v, want [/touch/simple]", calls)
	}
}

func TestADisabledStepIsSkippedGoingBack(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, stepDisabledFixture())

	// Back from step 2 asks for step 1, which is disabled, so it must carry on
	// to step 0 rather than bouncing forward and trapping the reader.
	w := post(t, s, "/klyfts/flow",
		url.Values{stepField: {"2", "1"}, formField(0, "mode"): {"simple"}}, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `id="e-`+formField(0, "mode")+`"`) {
		t.Error("going back past a disabled step did not reach the step before it")
	}
}

func TestADisabledStepIsNotInTheStepper(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, stepDisabledFixture())

	w := post(t, s, "/klyfts/flow",
		url.Values{stepField: {"0", "1"}, formField(0, "mode"): {"simple"}}, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}

	// Titles are generated from the declared position, so the hidden second step
	// is "Step 2" and its absence is what proves it was left out.
	body := w.Body.String()
	if strings.Contains(body, "Step 2") {
		t.Error("the stepper counts a step nobody can reach")
	}
	for _, want := range []string{"Step 1", "Step 3", "Review"} {
		if !strings.Contains(body, want) {
			t.Errorf("the stepper is missing %q", want)
		}
	}
}

func TestADisabledLastStepLandsOnTheReview(t *testing.T) {
	up := newUpstream(t)

	files := stepDisabledFixture()
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
form = "pick"

[[step]]
form = "extra"
visible = "{{ mode == 'advanced' }}"

[[submit]]
use = "write"

[submit.input]
target = "{{ mode }}"
`
	s := newServer(t, up, files)

	w := post(t, s, "/klyfts/flow",
		url.Values{stepField: {"0", "1"}, formField(0, "mode"): {"simple"}}, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}

	body := w.Body.String()
	if !strings.Contains(body, ">Mode<") {
		t.Error("the review does not list what was collected")
	}
	if !strings.Contains(body, "/klyfts/flow/submit") {
		t.Error("the review has no Run button, so the flow is a dead end")
	}
}

func TestTheStepperDropsALaterStepTheAnswersRuleOut(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, stepDisabledFixture())

	for _, tc := range []struct {
		name, mode string
		wantShown  bool
	}{
		{"an answer that keeps the later step", "advanced", true},
		{"an answer that rules it out", "simple", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Still on step 0, which is where the answer is being typed.
			w := post(t, s, "/klyfts/flow",
				url.Values{stepField: {"0"}, formField(0, "mode"): {tc.mode}}, unlocked())
			if w.Code != http.StatusOK {
				t.Fatalf("step: got %d", w.Code)
			}
			if got := strings.Contains(w.Body.String(), "Step 2"); got != tc.wantShown {
				t.Errorf("later step in the stepper: got %v, want %v", got, tc.wantShown)
			}
		})
	}
}

func TestLookingAheadDoesNotCallTheUpstream(t *testing.T) {
	up := newUpstream(t)

	files := stepDisabledFixture()
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
form = "pick"

[[request]]
use = "read"

[[step]]
form = "last"

[[submit]]
use = "write"

[submit.input]
target = "{{ mode }}"
`
	s := newServer(t, up, files)

	w := post(t, s, "/klyfts/flow",
		url.Values{stepField: {"0"}, formField(0, "mode"): {"simple"}}, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	if calls := up.calls(); len(calls) != 0 {
		t.Errorf("drawing the first step fetched for a later one: %v", calls)
	}
}

func TestAKlyftRunTakesNoDescriptionFromItsRequests(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["requests/write.toml"] = `
[input]
target = { required = true }

[meta]
title = "Touched {{ target }}"
what = "{{ target }}"

[send]
method = "POST"
path = "/touch/{{ target }}"
`
	s := newServer(t, up, files)

	w := submitSteps(t, s, "/klyfts/flow",
		url.Values{formField(0, "target"): {"web-01"}}, 0)
	if w.Code != http.StatusOK {
		t.Fatalf("submit: got %d", w.Code)
	}
	rec, ok := s.runs.Get(awaitSubmit(t, s, w))
	if !ok {
		t.Fatal("the run was not recorded")
	}

	if rec.Title != "Flow" {
		t.Errorf("the klyft run is titled %q, want its own title", rec.Title)
	}
	if len(rec.Details) != 0 {
		t.Errorf("the klyft run took details from a request: %v", rec.Details)
	}
	// The request it ran keeps its own, or the description went nowhere.
	if len(rec.Steps) != 1 || rec.Steps[0].Title != "Touched web-01" {
		t.Errorf("the request lost its description: %+v", rec.Steps)
	}
}

// review = false suppresses the confirmation screen, not the submit. Without a
// Run button the klyft collects values and offers no way to send them.
func TestAKlyftWithoutAReviewStillSubmits(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyfts/flow.toml"] = `
title = "Flow"
review = false

[[step]]
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	w := get(t, s, "/klyfts/flow", unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "/klyfts/flow/submit") {
		t.Error("the last step has no Run button, so the flow is a dead end")
	}
	if strings.Contains(body, ">Next<") {
		t.Error("the last step offers Next, and there is nowhere to go")
	}
}

func TestAnEarlierStepWithoutAReviewStillOffersNext(t *testing.T) {
	up := newUpstream(t)

	files := stepDisabledFixture()
	files["klyfts/flow.toml"] = `
title = "Flow"
review = false

[[step]]
form = "pick"

[[step]]
form = "last"

[[submit]]
use = "write"

[submit.input]
target = "{{ mode }}"
`
	s := newServer(t, up, files)

	w := get(t, s, "/klyfts/flow", unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "/klyfts/flow/submit") {
		t.Error("the first step offers Run, skipping the step after it")
	}
}

func TestWithoutAReviewTheLastReachableStepSubmits(t *testing.T) {
	up := newUpstream(t)

	files := stepDisabledFixture()
	files["klyfts/flow.toml"] = `
title = "Flow"
review = false

[[step]]
form = "pick"

[[step]]
form = "extra"
visible = "{{ mode == 'advanced' }}"

[[submit]]
use = "write"

[submit.input]
target = "{{ mode }}"
`
	s := newServer(t, up, files)

	w := post(t, s, "/klyfts/flow",
		url.Values{stepField: {"0"}, formField(0, "mode"): {"simple"}}, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "/klyfts/flow/submit") {
		t.Error("the last reachable step has no Run button")
	}

	// And the answer that keeps the later step puts Next back.
	w = post(t, s, "/klyfts/flow",
		url.Values{stepField: {"0"}, formField(0, "mode"): {"advanced"}}, unlocked())
	if strings.Contains(w.Body.String(), "/klyfts/flow/submit") {
		t.Error("Run appeared on a step that still has one after it")
	}
}

// A progress indicator with one entry says nothing: there is nowhere else to be.
func TestAOneStepFlowDrawsNoStepper(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyfts/flow.toml"] = `
title = "Flow"
review = false

[[step]]
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	w := get(t, s, "/klyfts/flow", unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), `aria-label="Progress"`) {
		t.Error("a one-step flow drew a progress indicator")
	}

	files["klyfts/flow.toml"] = strings.Replace(
		files["klyfts/flow.toml"], "review = false\n", "", 1)
	s = newServer(t, up, files)

	if w := get(t, s, "/klyfts/flow", unlocked()); !strings.Contains(w.Body.String(), `aria-label="Progress"`) {
		t.Error("a step and a review drew no progress indicator")
	}
}

// The panel draws a row from the started event, before any poll answers. Without
// the kind in it a klyft arrives looking like a request, so it draws the wrong
// icon and offers a details dialog it has nothing to put in.
func TestAStartedRunSaysWhichKindItIs(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	for _, tc := range []struct {
		name, path string
		form       url.Values
		want       string
	}{
		{"a request from a view button", "/actions/write?target=a", nil, KindRequest},
		{
			"a klyft submit", "/klyfts/flow/submit",
			url.Values{formField(0, "target"): {"a"}},
			KindKlyft,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.want == KindKlyft {
				carryDisplay(get(t, s, "/klyfts/flow", unlocked()).Body.String(), tc.form)
				nextStep(t, s, "/klyfts/flow", tc.form, unlocked())
			}
			w := post(t, s, tc.path, tc.form, unlocked())
			trigger := w.Header().Get("HX-Trigger")
			if !strings.Contains(trigger, `"kind":"`+tc.want+`"`) {
				t.Errorf("HX-Trigger %q does not say kind %q", trigger, tc.want)
			}
			// A submit answers with the running screen; an action answers with
			// JSON and its run is followed by id.
			if tc.want == KindKlyft {
				awaitSubmit(t, s, w)
			}
		})
	}
}

// And the same answer comes back on the poll, so a reload agrees with the event.
func TestARunReportsItsKind(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := submitSteps(t, s, "/klyfts/flow",
		url.Values{formField(0, "target"): {"a"}}, 0)
	awaitSubmit(t, s, w)

	_, rest, _ := strings.Cut(w.Body.String(), "/run/")
	id, _, _ := strings.Cut(rest, `"`)

	// The kind decides the row's whole shape, so it is visible as the klyft
	// icon and the expander rather than as a word.
	body := postPanel(t, s,
		`[{"id":"`+strings.TrimSpace(id)+`","request":"flow","kind":"`+KindKlyft+`","done":true,"outcome":"ok"}]`)
	if !strings.Contains(body, "k-run-open") {
		t.Errorf("a klyft run did not draw as one: %s", body)
	}
}

// A badge saying "30s" is not the feature. The label has to come with the
// mechanism, or a view that asks to refresh never does.
func TestAViewThatAsksToRefreshActuallyPolls(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"
refresh = "30s"

[[request]]
use = "read"

[[widget]]
type = "stat"
label = "Items"
value = "{{ len(items) }}"
`
	s := newServer(t, up, files)

	w := get(t, s, "/views/dash", unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("view: got %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{
		`hx-trigger="every 30000ms"`,
		`hx-disinherit="*"`,
		`hx-post="/views/dash"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the view does not refresh itself, %q is missing", want)
		}
	}
}

// And a view that did not ask stays still, rather than polling the upstream on
// a timer nobody configured.
func TestAViewWithoutRefreshDoesNotPoll(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	if body := get(t, s, "/views/dash", unlocked()).Body.String(); strings.Contains(body, "hx-trigger=\"every") {
		t.Error("a view with no refresh polls anyway")
	}
}

// The review lists what the form actually drew, so submit has to use the same
// scope. A control the form hid still had its stale value posted back in a
// hidden input, and the cheap read-back path took it, so the request carried a
// value the review promised was not part of the klyft.
func TestAHiddenControlsValueDoesNotReachSubmit(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
name = "advanced"
type = "toggle"
label = "Advanced"

[[element]]
name = "port"
type = "text"
label = "Port"
visible = "{{ advanced }}"

[output]
target = "{{ port }}"
`
	s := newServer(t, up, files)

	// advanced is off, so port is hidden. Its old value is still posted back.
	values := url.Values{formField(0, "port"): {"8006"}}
	carryDisplay(get(t, s, "/klyfts/flow", unlocked()).Body.String(), values)
	nextStep(t, s, "/klyfts/flow", values, unlocked())
	w := post(t, s, "/klyfts/flow/submit", values, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("submit: got %d", w.Code)
	}
	awaitSubmit(t, s, w)

	for _, call := range up.calls() {
		if strings.Contains(call, "8006") {
			t.Errorf("a hidden control's value reached the upstream: %s", call)
		}
	}
}

// The wiring check lets a step omit an input the form answers itself, with a
// default, or an env var. If nothing then applies them, the
// exemption is a hole: the config passes verify and the name is empty in the
// browser, which is the inversion of failing at load.
func TestAFormInputAnswersItselfWithADefault(t *testing.T) {
	up := newUpstream(t)

	t.Setenv("KLYFT_TEST_REGION", "eu-west")

	files := fixture()
	files["forms/pick.toml"] = `
[input]
flavour = { default = "small" }
region = { env = "KLYFT_TEST_REGION" }
[constants]
fixed = "locked"

[[element]]
name = "target"
type = "text"
label = "Target"
help = "{{ flavour }}/{{ fixed }}/{{ region }}"

[output]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	w := get(t, s, "/klyfts/flow", unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("step: got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "small/locked/eu-west") {
		t.Error("a form's own answers to its inputs never arrived")
	}
}

// All four button shapes, since each reaches its destination by a different
// line of code.
func TestEveryButtonSendsTheInputItWires(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyfts/flow.toml"] = "[input]\ntarget = {}\n" + strings.TrimPrefix(files["klyfts/flow.toml"], "\ntitle = \"Flow\"\n")
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"

[[widget]]
type = "button"
label = "Touch"
request = "write"

[widget.input]
target = "{{ 'from-the-widget' }}"

[[widget]]
type = "button"
label = "Open"
klyft = "flow"

[widget.input]
target = "{{ 'widget-to-klyft' }}"

[[widget]]
type = "table"
label = "Deployments"
source = "{{ items }}"

[[widget.column]]
type = "button"
label = "Open"
klyft = "flow"

[widget.column.input]
target = "{{ 'cell-to-klyft' }}"
`
	s := newServer(t, up, files)

	body := get(t, s, "/views/dash", unlocked()).Body.String()
	for _, want := range []string{"from-the-widget", "widget-to-klyft", "cell-to-klyft"} {
		if !strings.Contains(body, want) {
			t.Errorf("a button dropped the input it wires: %q is not in the page", want)
		}
	}
}

// A row missing the field is the ordinary way a wiring renders to nothing.
func TestAButtonDropsAWiringThatRenderedToNothing(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyfts/flow.toml"] = "[input]\ntarget = {}\n" + strings.TrimPrefix(files["klyfts/flow.toml"], "\ntitle = \"Flow\"\n")
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"

[[widget]]
type = "table"
label = "Deployments"
source = "{{ items }}"

[[widget.column]]
type = "button"
label = "Open"
klyft = "flow"

[widget.column.input]
target = "{{ row.missing_field }}"
`
	s := newServer(t, up, files)

	body := get(t, s, "/views/dash", unlocked()).Body.String()
	if !strings.Contains(body, "/klyfts/flow") {
		t.Fatal("the button did not render at all")
	}
	// The link itself, not the page: this klyft wires one input, so dropping it
	// leaves no query at all. Searching the whole document for the field name
	// matches any attribute that happens to end in the same letters.
	if strings.Contains(body, "/klyfts/flow?") {
		t.Error("a wiring that rendered to nothing was sent as an empty value")
	}
}

// The upstream must see the cancellation, not merely be abandoned by klyft.
func TestAFormRequestIsAbandonedWhenTheVisitorGoesAway(t *testing.T) {
	reached := make(chan struct{})
	cancelled := make(chan bool, 1)

	up := &upstream{}
	up.Server = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(reached)
		select {
		case <-r.Context().Done():
			cancelled <- true
		case <-time.After(5 * time.Second):
			cancelled <- false
		}
	}))
	t.Cleanup(up.Close)

	files := fixture()
	files["forms/pick.toml"] = `
[[request]]
use = "read"

[[element]]
name = "target"
type = "text"
label = "Target"

[output]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	ctx, cancel := context.WithCancel(t.Context())
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/klyfts/flow", nil)
	r.Host = localHost
	r.AddCookie(unlocked())

	go func() {
		<-reached
		cancel()
	}()
	s.ServeHTTP(httptest.NewRecorder(), r)

	if !<-cancelled {
		t.Error("the upstream call outlived the visitor who asked for it")
	}
}

// The case that makes reading a step back unsound: an element shown by a
// request's own output.
func TestASubmitKeepsAnAnswerWhoseVisibilityCameFromARequest(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["forms/pick.toml"] = `
[[request]]
use = "read"

[[element]]
name = "target"
type = "text"
label = "Target"
visible = "{{ len(items) > 0 }}"

[output]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	values := url.Values{formField(0, "target"): {"web-01"}}
	carryDisplay(get(t, s, "/klyfts/flow", unlocked()).Body.String(), values)
	nextStep(t, s, "/klyfts/flow", values, unlocked())
	w := post(t, s, "/klyfts/flow/submit", values, unlocked())
	if w.Code != http.StatusOK {
		t.Fatalf("submit: got %d", w.Code)
	}
	awaitSubmit(t, s, w)
	if !slices.Contains(up.calls(), "/touch/web-01") {
		t.Errorf("the answer never reached the submit request; upstream saw %v", up.calls())
	}
}

// A default reading a sibling is resolved in declaration order, the same as a
// request's. Following Go's map iteration instead would make what a form
// collects differ between two loads of the same config.
func TestAFormResolvesItsOwnInputsInAStableOrder(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["forms/pick.toml"] = `
[input]
a = { default = "1" }
b = { default = "{{ a }}2" }
c = { default = "{{ b }}3" }
d = { default = "{{ c }}4" }

[[element]]
name = "target"
type = "text"
label = "Target"
help = "{{ d }}"

[output]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	body := get(t, s, "/klyfts/flow", unlocked()).Body.String()
	if !strings.Contains(body, "1234") {
		t.Error("the chain of defaults did not resolve in order")
	}
}

// A view and a klyft each declare a title and an icon. Both were decoded and
// never read, so the sidebar drew a blank entry and the config said something
// that never happened. The entry's own name and icon still win when it sets
// them.
func TestTheSidebarFallsBackToTheTargetsOwnTitleAndIcon(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyft.toml"] = strings.Replace(files["klyft.toml"],
		"[[sidebar]]\nname = \"Dash\"\nview = \"dash\"\n",
		"[[sidebar]]\nview = \"dash\"\n\n[[sidebar]]\nklyft = \"flow\"\n", 1)
	files["views/dash.toml"] = `
title = "The Dashboard"
icon = "server"

[[widget]]
type = "stat"
label = "One"
value = "1"
`
	s := newServer(t, up, files)

	body := get(t, s, "/views/dash", unlocked()).Body.String()
	nav, _, _ := strings.Cut(body, `id="content"`)
	for _, want := range []string{"The Dashboard", "Flow"} {
		if !strings.Contains(nav, want) {
			t.Errorf("the sidebar does not name the target %q", want)
		}
	}
	// The rendered SVG carries no name, so compare against the real one. A
	// missing icon falls back to a box, which would not match.
	if !strings.Contains(nav, string(web.Icon("server", 16))) {
		t.Error("the sidebar does not use the view's own icon")
	}
}

// Every request block a view names runs when the view draws, whatever its
// method. klyft cannot tell a read from a write: a GET deletes things in plenty
// of APIs, so the method is not evidence of anything, and skipping a block on
// the strength of it meant a line in the config quietly never ran.
func TestAViewRunsEveryBlockTheConfigWrote(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "write"

  [request.input]
  target = "on-load"

[[widget]]
type = "stat"
label = "Items"
value = "1"
`
	s := newServer(t, up, files)

	if w := get(t, s, "/views/dash", unlocked()); w.Code != http.StatusOK {
		t.Fatalf("view: got %d", w.Code)
	}
	if calls := up.calls(); len(calls) != 1 || calls[0] != "/touch/on-load" {
		t.Errorf("the view's own request block did not run: %v", calls)
	}
}

// Every response rather than the pages alone, because the policy is set in one
// place for all of them and a route added later must not be able to slip past
// it. See setSecurityHeaders for what each directive is for.
func TestEveryResponseCarriesASecurityPolicy(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	for _, path := range []string{"/views/dash", "/klyfts/flow", "/unlock"} {
		h := get(t, s, path, unlocked()).Header()
		csp := h.Get("Content-Security-Policy")
		for _, want := range []string{
			"frame-ancestors 'none'", "object-src 'none'",
			"base-uri 'none'", "form-action 'self'",
		} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: the policy is missing %q\n%s", path, want, csp)
			}
		}
		if h.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: X-Frame-Options = %q", path, h.Get("X-Frame-Options"))
		}
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", path, h.Get("X-Content-Type-Options"))
		}
		if h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control = %q", path, h.Get("Cache-Control"))
		}
	}

	// The exception, or every page load re-fetches the stylesheet. The asset URL
	// carries a content hash, so it is safe to keep.
	if cc := get(t, s, web.AssetPrefix+"app.css").Header().Get("Cache-Control"); !strings.Contains(cc, "max-age") {
		t.Errorf("a hashed asset is not cacheable: Cache-Control = %q", cc)
	}
}

// The policy admits no inline script except the one the page repeats the nonce
// on. If the two disagree the theme block is blocked and every dark-mode
// visitor gets a white flash, so they have to be checked together.
func TestTheInlineScriptCarriesTheNoncePolicyAdmits(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := get(t, s, "/views/dash", unlocked())
	csp := w.Header().Get("Content-Security-Policy")

	_, rest, found := strings.Cut(csp, "'nonce-")
	if !found {
		t.Fatalf("the policy admits no inline script at all:\n%s", csp)
	}
	nonce, _, _ := strings.Cut(rest, "'")
	if nonce == "" {
		t.Fatal("the policy carries an empty nonce")
	}
	if !strings.Contains(w.Body.String(), `<script nonce="`+nonce+`">`) {
		t.Error("the inline script does not carry the nonce the policy admits")
	}

	// Two responses must not share one, or a nonce is only decoration.
	other := get(t, s, "/views/dash", unlocked()).Header().Get("Content-Security-Policy")
	if other == csp {
		t.Error("two responses were given the same nonce")
	}
}

// DNS rebinding is what a loopback bind alone does not stop. A page on
// evil.example, whose name is made to resolve to 127.0.0.1, becomes same-origin
// with klyft, so the Sec-Fetch-Site check passes and the page can both act and
// read the answers. The one thing it cannot forge is the Host header.
func TestARequestForAnotherHostIsRefused(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	for _, tc := range []struct {
		host string
		want int
	}{
		{"localhost:55938", http.StatusOK},
		{"127.0.0.1:55938", http.StatusOK},
		{"[::1]:55938", http.StatusOK},
		{"evil.example", http.StatusMisdirectedRequest},
		{"klyft.internal:55938", http.StatusMisdirectedRequest},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/views/dash", nil)
		r.Host = tc.host
		r.AddCookie(unlocked())
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)

		if w.Code != tc.want {
			t.Errorf("Host %q: got %d, want %d", tc.host, w.Code, tc.want)
		}
	}
	if calls := up.calls(); len(calls) != 3 {
		t.Errorf("a refused host still reached the upstream: %v", calls)
	}
}

// A wider bind is a decision the operator already made, and reaching such an
// instance through a proxy means arriving under a name only they know.
func TestAWiderBindAcceptsAnyHost(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyft.toml"] = strings.Replace(files["klyft.toml"],
		"[api]", "[server]\nbind = \"0.0.0.0\"\n\n[api]", 1)
	s := newServer(t, up, files)

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/views/dash", nil)
	r.Host = "klyft.example"
	r.AddCookie(unlocked())
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("got %d, want the request served", w.Code)
	}
}

// klyft asks for a credential and keeps it in a month-long cookie. Nothing in
// the UI reached POST /forget, so a visitor on a shared machine had no way to
// clear it.
func TestTheSidebarOffersToForgetAStoredCredential(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	if body := get(t, s, "/views/dash", unlocked()).Body.String(); !strings.Contains(body, `action="/forget"`) {
		t.Error("nothing offers to clear the stored credential")
	}

	// Nothing to forget when the instance never asked. A button that cannot do
	// anything is klyft claiming something it cannot.
	files := fixture()
	files["klyft.toml"] = strings.Replace(files["klyft.toml"],
		"input = true", "env = \"KLYFT_TEST_TOKEN\"", 1)
	t.Setenv("KLYFT_TEST_TOKEN", "from-the-environment")

	env := newServer(t, up, files)
	if body := get(t, env, "/views/dash").Body.String(); strings.Contains(body, `action="/forget"`) {
		t.Error("an env-credential instance offers to forget something it never asked for")
	}
}

func TestQueryDoesNotPrefillAnUndeclaredInput(t *testing.T) {
	s := newServer(t, newUpstream(t), fixture())
	body := get(t, s, "/klyfts/flow?target=web-01", unlocked()).Body.String()
	if strings.Contains(body, "web-01") {
		t.Error("undeclared query parameter reached the form")
	}
}

// An unset env var with no default is empty here, as it is in a request.
func TestAFormResolvesAnUnsetEnvLikeARequestDoes(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["forms/pick.toml"] = `
[input]
region = { env = "KLYFT_TEST_DEFINITELY_NOT_SET" }

[[element]]
name = "target"
type = "text"
label = "Target"
visible = "{{ region == '' }}"

[output]
target = "{{ target }}"
`
	s := newServer(t, up, files)

	body := get(t, s, "/klyfts/flow", unlocked()).Body.String()
	if !strings.Contains(body, formField(0, "target")) {
		t.Error("an unset env var left the name undefined, so the control did not draw")
	}
}

// A fractional interval, which is where truncating to whole seconds went wrong.
func TestARefreshKeepsTheIntervalItAsksFor(t *testing.T) {
	for every, want := range map[string]string{
		"999ms":  `every 999ms`,
		"1500ms": `every 1500ms`,
		"30s":    `every 30000ms`,
	} {
		up := newUpstream(t)
		files := fixture()
		files["views/dash.toml"] = "title = \"Dash\"\nrefresh = \"" + every + "\"\n\n" +
			"[[widget]]\ntype = \"stat\"\nlabel = \"One\"\nvalue = \"1\"\n"

		body := get(t, newServer(t, up, files), "/views/dash", unlocked()).Body.String()
		if !strings.Contains(body, want) {
			t.Errorf("refresh = %q did not render %q", every, want)
		}
	}
}

// live.Swap promises a request in flight keeps the config it started with,
// which holds only for a handler that loads the pointer once. Walking the
// sidebar took the length from one snapshot and the element from the next, so a
// reload landing mid-loop indexed a shorter slice with the longer one's index.
func TestSidebarSurvivesAReloadMidRender(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	// Dividers go nowhere, so the index walks every entry rather than
	// redirecting off the first one, which is what widens the window.
	base := s.conf()
	long, short := *base, *base
	long.Global.Sidebar = make([]config.SidebarEntry, 256)
	for i := range long.Global.Sidebar {
		long.Global.Sidebar[i] = config.SidebarEntry{Divider: true}
	}
	short.Global.Sidebar = long.Global.Sidebar[:1]

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20000 {
			s.live.Swap(&long)
			s.live.Swap(&short)
		}
	}()

	for {
		select {
		case <-done:
			return
		default:
			get(t, s, "/", unlocked())
			get(t, s, "/views/dash", unlocked())
		}
	}
}

// An expression that cannot be read is a config mistake, and klyft answers it
// the way an omitted condition is answered: shown, and enabled. Hiding on
// error was the one case that removed something the reader came for, and it
// removed it without a trace on the page.
func TestAnUnreadableConditionTakesItsDefault(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	// items is in scope, so this passes the load-time scope check and fails
	// only when evaluated.
	broken := config.Expr("{{ items.nope.deeper }}")
	scope := eval.Scope{"items": []any{}}

	if !s.shown(broken, scope, "test", "t") {
		t.Error("a broken visible hid the control, want it shown")
	}
	if s.off(broken, scope, "test", "t") {
		t.Error("a broken disabled turned the control off, want it enabled")
	}
}

// Load counts a declared default as satisfying `required`, and the request path
// resolves one before refusing on an unset environment variable. The form path
// warned first, so the same declaration was silent in a request and noisy on
// every render of a step.
func TestAFormInputTakesItsDefaultBeforeComplainingAboutTheEnvironment(t *testing.T) {
	var logged bytes.Buffer
	up := newUpstream(t)
	s := newServer(t, up, fixture(), func(o *Options) {
		o.Logger = slog.New(slog.NewTextHandler(&logged, nil))
	})

	decl := config.InputDecl{
		Required: true,
		Env:      "KLYFT_TEST_VARIABLE_THAT_IS_NOT_SET",
		Default:  config.Value{Literal: "fallback"},
	}
	got := s.resolveStepInput("target", decl, "", bindings{}, bindings{}).value

	if got != "fallback" {
		t.Errorf("got %#v, want the declared default", got)
	}
	if strings.Contains(logged.String(), "is not set") {
		t.Errorf("warned about a declaration load accepts:\n%s", logged.String())
	}
}

// A confirm reads row fields, and a row is whatever the API sent. A row missing
// one cannot word its question, and the question is the only thing between a
// click and a delete, so the button asks anyway.
func TestARowMissingAFieldStillAsksBeforeItFires(t *testing.T) {
	up := newUpstreamWith(t, `{"data":[{"service":"web","owner":"platform"},{"service":"api"}]}`)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"

[[widget]]
type = "table"
source = "{{ items }}"

  [[widget.column]]
  label = "Delete"
  type = "button"
  style = "destructive"
  request = "write"
  confirm = "{{ 'Delete ' + row.service + ', owned by ' + row.owner + '?' }}"

    [widget.column.input]
    target = "{{ row.service }}"
`
	s := newServer(t, up, files)
	body := get(t, s, "/views/dash", unlocked()).Body.String()

	// Both rows ask. The count is what matters: one dialog per button.
	if got := strings.Count(body, ` closedby="any" class="k-confirm`); got != 2 {
		t.Errorf("%d of 2 rows ask before firing:\n%s", got, body)
	}
	// The row that could be worded says so in full.
	if !strings.Contains(body, "Delete web, owned by platform?") {
		t.Error("the complete row lost its question")
	}
	// The row that could not still names itself and the action, and says which
	// part klyft could not fill in.
	if !strings.Contains(body, "Delete api, owned by undefined?") {
		t.Errorf("the incomplete row does not name what is missing:\n%s", body)
	}
	// The action lives inside the dialog, so a loose one is a button that fires
	// without asking. Two rows, two actions, both behind a question.
	if got := strings.Count(body, `hx-post="/actions/write`); got != 2 {
		t.Errorf("%d actions for 2 rows", got)
	}
}

// A row field the API sent as null is a value, not a missing name.
//
// klyft fills in what the row never carried, which is what stops a question
// asserting a number it does not have. A null is different: the API answered,
// and an expression written to handle that answer has to see it. Filling first
// would beat a config that was already right.
//
// The same expression in a cell renders the author's fallback, so the two paths
// have to agree about what the file says.
func TestANullRowFieldIsLeftForTheConfigToHandle(t *testing.T) {
	up := newUpstreamWith(t, `{"data":[{"service":"web","note":null}]}`)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"

[[widget]]
type = "table"
source = "{{ items }}"

  [[widget.column]]
  label = "Note"
  value = "{{ row.note ?? 'no note attached' }}"

  [[widget.column]]
  label = "Delete"
  type = "button"
  style = "destructive"
  request = "write"
  confirm = "{{ row.note ?? 'no note attached' }}"

    [widget.column.input]
    target = "{{ row.service }}"
`
	s := newServer(t, up, files)
	body := get(t, s, "/views/dash", unlocked()).Body.String()

	// Twice: once in the cell, once in the question. Both are the same
	// expression over the same row.
	if got := strings.Count(body, "no note attached"); got != 2 {
		t.Errorf("the config's own answer for a null appears %d times, want 2:\n%s", got, body)
	}
	if strings.Contains(body, undefinedValue) {
		t.Errorf("klyft wrote %q over a value the API actually sent:\n%s", undefinedValue, body)
	}
}

// The same missing field, written as interpolation instead of concatenation.
//
// This is the shape that reads as a lie rather than as a gap. Concatenating a
// missing name errors, so the whole question comes out empty and is obviously
// broken; interpolating one renders nothing in its slot, so the sentence around
// it survives and goes on asserting. "has  attached volumes" is a claim about a
// row klyft has no volume count for at all.
func TestAnInterpolatedMissingFieldDoesNotAssertWhatKlyftDoesNotKnow(t *testing.T) {
	up := newUpstreamWith(t, `{"data":[{"service":"web","volumes":3},{"service":"api"}]}`)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"

[[widget]]
type = "table"
source = "{{ items }}"

  [[widget.column]]
  label = "Delete"
  type = "button"
  style = "destructive"
  request = "write"
  confirm = "DANGER: {{ row.service }} has {{ row.volumes }} attached volumes"

    [widget.column.input]
    target = "{{ row.service }}"
`
	s := newServer(t, up, files)
	body := get(t, s, "/views/dash", unlocked()).Body.String()

	if !strings.Contains(body, "DANGER: web has 3 attached volumes") {
		t.Error("the complete row lost its question")
	}
	if !strings.Contains(body, "DANGER: api has undefined attached volumes") {
		t.Errorf("the incomplete row does not name what is missing:\n%s", body)
	}
	// The exact sentence this exists to prevent: the claim with its number
	// silently removed, which reads as though klyft counted and found none.
	if strings.Contains(body, "DANGER: api has  attached volumes") {
		t.Error("the question asserts a volume count klyft never had")
	}
}

// A button that opens a klyft draws as an anchor, and an anchor once carried no
// confirmation at all: the config declared one and klyft never asked it. Both
// shapes go through the same dialog now, so this pins the anchor branch.
func TestAKlyftButtonAsksItsConfirmLikeAnyOther(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "read"

[[widget]]
type = "button"
label = "Tear down"
style = "destructive"
klyft = "flow"
confirm = "This wipes everything. Continue?"

[[widget]]
type = "table"
source = "{{ items }}"
row_name = "{{ row.id }}"

  [[widget.column]]
  type = "button"
  label = "Wipe"
  style = "destructive"
  klyft = "flow"
  confirm = "Wipe {{ row.id }}?"
`
	s := newServer(t, up, files)

	body := get(t, s, "/views/dash", unlocked()).Body.String()

	// The widget button and one per table row, all of them klyft-opening links.
	for _, question := range []string{"This wipes everything. Continue?", "Wipe a?", "Wipe b?"} {
		if !strings.Contains(body, question) {
			t.Errorf("the question %q was never asked", question)
		}
	}
	// Every link lives inside a confirmation, so there is no copy outside that a
	// click, or a middle click, could reach without answering first.
	dialogs := strings.Count(body, ` closedby="any" class="k-confirm`)
	links := strings.Count(body, `href="/klyfts/flow`)
	if dialogs == 0 || dialogs != links {
		t.Errorf("%d confirmations hold %d klyft links, want one each", dialogs, links)
	}
}
