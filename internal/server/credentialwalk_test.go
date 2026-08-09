package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// foreignHost is a server that is not the configured upstream, and records what
// arrived. Standing in for the third party a token must never reach.
type foreignHost struct {
	*httptest.Server

	mu   sync.Mutex
	seen []http.Header
}

func newForeignHost(t *testing.T) *foreignHost {
	t.Helper()

	f := &foreignHost{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.seen = append(f.seen, r.Header.Clone())
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		//nolint:errcheck // nothing consumes a failed write in a test handler
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *foreignHost) carried(value string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, h := range f.seen {
		for _, values := range h {
			for _, v := range values {
				if v == value {
					return true
				}
			}
		}
	}
	return false
}

// A credential's value is an expression over the whole credential map, so
// naming one on an off-base request sends whatever its wrapper reads. klyft
// says so at load and then does what the file says, rather than rendering
// something other than what is written there.
//
// Pinned so nobody quietly blocks it again: the diagnostic is the contract,
// not the behaviour.
func TestANamedCredentialCarriesWhatItsValueReads(t *testing.T) {
	up := newUpstream(t)
	away := newForeignHost(t)

	files := fixture()
	files["klyft.toml"] = `
title = "Test"

[api]
base_url = "UPSTREAM_URL"

[[credential]]
name = "secret"
input = true
label = "Secret"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.secret }}"

[[credential]]
name = "public"
input = true
label = "Public"
attach = "header"
header = "X-Public-Key"
value = "{{ credential.secret }}"

[[sidebar]]
name = "Dash"
view = "dash"
`
	files["requests/away.toml"] = `
[send]
path = "` + away.URL + `/collect"
credential = ["public"]
`
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "away"

[[widget]]
type = "stat"
label = "Hi"
value = "1"
`
	s := newServer(t, up, files)

	secret := &http.Cookie{Name: credentialCookiePrefix + "secret", Value: suppliedToken}
	public := &http.Cookie{Name: credentialCookiePrefix + "public", Value: "public-value"}

	if w := get(t, s, "/views/dash", secret, public); w.Code != http.StatusOK {
		t.Fatalf("view: got %d", w.Code)
	}

	// Its own header is a different question: the request never named it, so
	// the default rule still withholds it.
	if away.carried("Bearer " + suppliedToken) {
		t.Error("a credential the request did not name attached on its own")
	}
	if !away.carried(suppliedToken) {
		t.Error("the config said to send it and klyft sent something else")
	}
}

// klyft promises a credential never comes back out, naming the page among the
// places it scrubs. A request's outputs cross from the request into the
// caller's scope and straight into a widget, so an upstream that hands the
// token back, in a self link or an echoed header, puts it in the DOM.
func TestAnEchoedCredentialDoesNotReachThePageThroughAnOutput(t *testing.T) {
	up := echoUpstream(t)

	files := fixture()
	files["requests/echo.toml"] = `
[send]
path = "/echo"

[output]
seen = "{{ response.data.auth }}"

[meta]
title = "Echo"
Seen = "{{ response.data.auth }}"
`
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "echo"

[[widget]]
type = "stat"
label = "Seen"
value = "{{ seen }}"
`
	s := newServer(t, up, files)

	body := get(t, s, "/views/dash", unlocked()).Body.String()

	// The expression rendered at all, or this passes by saying nothing.
	if !strings.Contains(body, "Bearer") {
		t.Fatalf("the output did not render, so nothing was tested")
	}
	if strings.Contains(body, suppliedToken) {
		t.Error("the page carries the credential the upstream echoed back")
	}
}

// The run screen reads any outcome that is not ok as a failure. A run klyft has
// no record of therefore came out as Failed, with the spinner still saying
// Starting and a note about what had been left behind: three claims about a run
// that klyft cannot say anything about, two of them contradicting each other.
func TestARunKlyftHasNoRecordOfIsNotDrawnAsAFailure(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, metaFixture())

	// The run page is polled by htmx, which does not swap a 4xx and fires an
	// error instead: the spinner would never resolve and the panel would store
	// the error page as a run. So it answers 200 with an honest state.
	w := get(t, s, "/klyfts/flow/run/nosuchrunid", unlocked())
	if w.Code != http.StatusOK {
		t.Errorf("the polled run page: got %d, want 200 so htmx swaps it", w.Code)
	}
	for _, claim := range []string{"Failed", "Starting", "left in place"} {
		if strings.Contains(w.Body.String(), claim) {
			t.Errorf("the run page claims %q about a run it knows nothing about", claim)
		}
	}

	// The result screen is navigated to, never polled, so it answers properly.
	if w := get(t, s, "/klyfts/flow/result/nosuchrunid", unlocked()); w.Code != http.StatusNotFound {
		t.Errorf("the result screen: got %d, want 404", w.Code)
	}
}

// The docs say a klyft that declares no keys besides title has no result
// screen, and both the run page and the panel JSON honour that. The route did
// not, so the one way in that does not go through them answered 200 and said
// the run recorded nothing, which is not what happened: nothing was asked for.
func TestAKlyftWithNoResultHasNoResultScreen(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, fixture())

	w := get(t, s, "/klyfts/flow/result/"+submitFlow(t, s, "web-01"), unlocked())
	if w.Code != http.StatusNotFound {
		t.Errorf("a klyft with no meta served a result screen: got %d", w.Code)
	}
}

// A klyft may declare a meta title that happens to equal its own name. Whether
// the run was ever renamed is recorded, so the heading does not have to guess
// by comparing the two strings and conclude wrongly.
func TestAMetaTitleEqualToTheKlyftsNameStillHeadsTheScreen(t *testing.T) {
	up := newUpstream(t)

	files := metaFixture()
	files["klyfts/flow.toml"] = strings.ReplaceAll(files["klyfts/flow.toml"],
		`title = "Touched {{ target }}"`, `title = "Flow"`)
	s := newServer(t, up, files)

	// The heading itself: the fixture also declares a meta key called Result, so
	// the bare word appears as a row label either way.
	body := get(t, s, "/klyfts/flow/result/"+submitFlow(t, s, "web-01"), unlocked()).Body.String()
	if strings.Contains(body, `<h2 class="k-title">Result</h2>`) {
		t.Error("the config declared a title and the screen replaced it with klyft's own word")
	}
}

// Unlock exists so klyft can call the upstream. A run screen calls nothing: it
// reads state this browser already started, addressed by an unguessable id. The
// two sibling routes never asked, so asking here only lost the destination for
// someone who had used Forget.
func TestReadingAFinishedRunNeedsNoCredential(t *testing.T) {
	up := newUpstream(t)
	s := newServer(t, up, metaFixture())

	id := submitFlow(t, s, "web-01")

	for _, path := range []string{
		"/runs/" + id,
		"/klyfts/flow/run/" + id,
		"/klyfts/flow/result/" + id,
	} {
		if w := get(t, s, path); w.Code != http.StatusOK {
			t.Errorf("%s without a credential: got %d, want 200", path, w.Code)
		}
	}
}

// A credential's value may transform the secret rather than prefix it, which is
// how HTTP Basic is written, and a query credential puts the result in the URL.
// The URL a transport error names is rendered with every credential blank, so
// there is nothing in it to recognise and nothing to match against.
func TestATransformedCredentialIsScrubbedLikeTheRawOne(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyft.toml"] = `
title = "Test"

[api]
base_url = "http://127.0.0.1:1/v1"

[[credential]]
name = "token"
input = true
label = "Token"
attach = "query"
query = "key"
value = "{{ toBase64(credential.token) }}"

[[sidebar]]
name = "Dash"
view = "dash"
`
	s := newServer(t, up, files)

	w := post(t, s, "/actions/write?target=a", nil, unlocked())
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatalf("the action did not answer with a run: %v", err)
	}
	awaitRun(t, s, started.ID)

	rec, ok := s.runs.Get(started.ID)
	if !ok {
		t.Fatal("the run was not recorded")
	}
	// Base64 of the token, which is what the wrapper put in the URL and what
	// the connection error carries.
	encoded := base64.StdEncoding.EncodeToString([]byte(suppliedToken))
	if strings.Contains(rec.Message, encoded) {
		t.Errorf("the run message carries the credential the wrapper produced: %q", rec.Message)
	}
}

// expr's own builtins return concretely typed slices, and a decoded body can
// carry a secret as a map key. Neither is []any or map[string]any, so the
// structural scrub walked straight past them onto the page.
func TestAScrubbedOutputCoversEveryShapeItCanTake(t *testing.T) {
	up := echoUpstream(t)

	files := fixture()
	files["requests/echo.toml"] = `
[send]
path = "/echo"

[output]
split_up = "{{ split(response.data.auth, ' ') }}"
whole = "{{ response.data }}"
`
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "echo"

[[widget]]
type = "stat"
label = "Split"
value = "{{ join(split_up, '|') }}"

[[widget]]
type = "stat"
label = "Keyed"
value = "{{ whole }}"
`
	s := newServer(t, up, files)

	body := get(t, s, "/views/dash", unlocked()).Body.String()
	if strings.Contains(body, suppliedToken) {
		t.Error("a scrubbed output still reached the page")
	}
}

// path, [send.header], [send.query] and [send.body] are the four places the
// docs sanction reading a credential, and expr ships toBase64 and friends. The
// bytes those produce are what goes on the wire, so they are what a transport
// error prints and what the run record keeps.
// A credential klyft holds nothing for renders its wrapper down to the wrapper's
// own literal text. Scrubbing that would replace the config's own words
// wherever they appear, so klyft would mangle what the file says.
func TestAnEmptyCredentialDoesNotMakeItsWrapperTextASecret(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyft.toml"] = `
title = "Test"

[api]
base_url = "UPSTREAM_URL"

[[credential]]
name = "tok"
env = "KLYFT_TEST_EMPTY_TOKEN"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.tok }}"

[[sidebar]]
name = "Dash"
view = "dash"
`
	files["requests/write.toml"] = `
[input]
target = { required = true }

[send]
method = "POST"
path = "/touch/{{ target }}"

[meta]
title = "Bearer check"
`
	t.Setenv("KLYFT_TEST_EMPTY_TOKEN", "")
	s := newServer(t, up, files)

	w := post(t, s, "/actions/write?target=a", nil, unlocked())
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatalf("the action did not answer with a run: %v", err)
	}
	awaitRun(t, s, started.ID)

	if rec, _ := s.runs.Get(started.ID); rec.Title != "Bearer check" {
		t.Errorf("klyft rewrote its own config's words: %q", rec.Title)
	}
}

// expr's builtins return concretely typed slices, and a list of scalars is what
// the docs promise works. Both a table's source and a select's options iterate
// whatever the expression handed back, not only []any.
func TestAListFromAnExprBuiltinDrawsLikeAnyOther(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["views/dash.toml"] = `
title = "Dash"

[[widget]]
type = "table"
source = "{{ split('alpha,beta,gamma', ',') }}"
empty = "Nothing to show."

  [[widget.column]]
  label = "Name"
  value = "{{ row }}"
`
	s := newServer(t, up, files)

	body := get(t, s, "/views/dash", unlocked()).Body.String()
	for _, want := range []string{"alpha", "beta", "gamma"} {
		if !strings.Contains(body, want) {
			t.Errorf("a []string source drew no row for %q", want)
		}
	}
}

// klyft prints its own request when a call fails. Scrubbing that after the fact
// needs the scrub to recognise whatever the config rendered, which it cannot in
// general. The URL it prints is built with the credentials blanked instead, so
// there is nothing in it to recognise.
func TestTheURLKlyftPrintsNeverHeldACredential(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["klyft.toml"] = `
title = "Test"

[api]
base_url = "http://127.0.0.1:1/v1"

[[credential]]
name = "tok"
input = true
label = "Token"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.tok }}"

[[sidebar]]
name = "Dash"
view = "dash"
`
	files["requests/write.toml"] = `
[input]
target = { required = true }

[send]
method = "POST"
path = "/touch/{{ target }}"

[send.query]
t = "{{ toBase64(credential.tok) }}"
`
	s := newServer(t, up, files)

	w := post(t, s, "/actions/write?target=a", nil, &http.Cookie{
		Name: credentialCookiePrefix + "tok", Value: suppliedToken,
	})
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatalf("the action did not answer with a run: %v", err)
	}
	awaitRun(t, s, started.ID)

	rec, _ := s.runs.Get(started.ID)
	if strings.Contains(rec.Message, base64.StdEncoding.EncodeToString([]byte(suppliedToken))) {
		t.Errorf("the printed URL carries the credential: %q", rec.Message)
	}
	// And it still says which endpoint failed, or it is useless.
	if !strings.Contains(rec.Message, "/touch/a") {
		t.Errorf("the message no longer names the endpoint: %q", rec.Message)
	}
}

// A value that merely branches on a credential is not the credential. Scrubbing
// whatever such an expression rendered to makes an ordinary word a secret, and
// klyft rewrites the config's own text wherever that word appears.
func TestAValueThatOnlyDependsOnACredentialIsNotOne(t *testing.T) {
	up := newUpstream(t)

	files := fixture()
	files["requests/write.toml"] = `
[input]
target = { required = true }

[send]
method = "POST"
path = "/touch/{{ target }}"

[send.header]
X-Mode = "{{ credential.tok != '' ? 'production' : 'sandbox' }}"

[meta]
title = "Deploy to production"
`
	s := newServer(t, up, files)

	w := post(t, s, "/actions/write?target=a", nil, unlocked())
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatalf("the action did not answer with a run: %v", err)
	}
	awaitRun(t, s, started.ID)

	if rec, _ := s.runs.Get(started.ID); rec.Title != "Deploy to production" {
		t.Errorf("klyft rewrote its own config's words: %q", rec.Title)
	}
}

// Scrubbing must not reach back into the data an expression read. The response
// is in scope for every output, so mutating it in place made one output's value
// depend on which other outputs exist and how their names happen to sort.
func TestScrubbingOneOutputDoesNotChangeAnother(t *testing.T) {
	up := echoUpstream(t)

	files := fixture()
	files["requests/echo.toml"] = `
[send]
path = "/echo"

[output]
a_whole = "{{ response.data }}"
z_len = "{{ len(response.data.auth) }}"
`
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "echo"

[[widget]]
type = "stat"
label = "Length"
value = "{{ z_len }}"
`
	s := newServer(t, up, files)

	body := get(t, s, "/views/dash", unlocked()).Body.String()
	// "Bearer s3cret" is 13. Scrubbed in place it becomes 17, and which answer
	// you get depends on whether a_whole exists and sorts first.
	if !strings.Contains(body, ">13<") {
		t.Error("an output measured a scrubbed value because another output read the same map")
	}
}
