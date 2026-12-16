package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/web"
)

// The config must name a server that does not exist until the test starts one.
const upstreamPlaceholder = "UPSTREAM_URL"

// upstream stands in for the API klyft is pointed at, and records what reached
// it so a test can assert that a locked instance called nothing.
type upstream struct {
	*httptest.Server

	mu    sync.Mutex
	paths []string
	auth  []string
}

func newUpstream(t *testing.T) *upstream {
	t.Helper()
	return newUpstreamWith(t, `{"data":[{"id":"a"},{"id":"b"}]}`)
}

// newUpstreamWith answers the same body to everything, for a test that needs a
// particular shape of row rather than the default pair.
func newUpstreamWith(t *testing.T, body string) *upstream {
	t.Helper()

	up := &upstream{}
	up.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up.mu.Lock()
		up.paths = append(up.paths, r.URL.Path)
		up.auth = append(up.auth, r.Header.Get("Authorization"))
		up.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		//nolint:errcheck // nothing consumes a failed write in a test handler
		w.Write([]byte(body))
	}))
	t.Cleanup(up.Close)
	return up
}

func (u *upstream) calls() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.paths...)
}

func (u *upstream) lastAuth() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.auth) == 0 {
		return ""
	}
	return u.auth[len(u.auth)-1]
}

// newServer loads a config written into a temp directory and serves it.
//
// The config goes through the real loader and validator, so a fixture that
// would not start klyft fails the test rather than exercising a shape no
// running instance can reach.
func newServer(t *testing.T, up *upstream, files map[string]string, adjust ...func(*Options)) *Server {
	t.Helper()

	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("creating %s: %v", filepath.Dir(path), err)
		}
		body = strings.ReplaceAll(body, upstreamPlaceholder, up.URL)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}

	cfg, diags, err := config.LoadAndValidate(root)
	if err != nil {
		t.Fatalf("loading the fixture: %v", err)
	}
	if diags.HasErrors() {
		t.Fatalf("the fixture is not a valid config:\n%s", diags.Error())
	}

	opts := Options{
		Config: cfg,
		Root:   root,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, a := range adjust {
		a(&opts)
	}

	s, err := New(opts)
	if err != nil {
		t.Fatalf("building the server: %v", err)
	}
	return s
}

// unlocked returns a cookie carrying the credential value the fixture expects,
// so a test can reach past the unlock screen without going through it.
const suppliedToken = "s3cret"

func unlocked() *http.Cookie {
	return &http.Cookie{Name: credentialCookiePrefix + "token", Value: suppliedToken}
}

// localHost is what a browser talking to a klyft on loopback sends. httptest
// defaults to example.com, which is a host this instance is not.
const localHost = "localhost:55938"

func get(t *testing.T, s *Server, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	r.Host = localHost
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func post(
	t *testing.T, s *Server, path string, form url.Values, cookies ...*http.Cookie,
) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(
		t.Context(), http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Host = localHost
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

// awaitSubmit blocks until the run a submit started has finished.
//
// A submit answers as soon as the run is recorded and does the work in a
// detached goroutine, so asserting on the upstream right after the post is a
// race. Returns the run's id, so a test can go on to ask what it recorded.
func awaitSubmit(t *testing.T, s *Server, w *httptest.ResponseRecorder) string {
	t.Helper()

	// A fast run can finish before the first render. Only unfinished runs
	// have a polling URL, but the panel always gets the accepted run ID.
	var events map[string]map[string]string
	if err := json.Unmarshal([]byte(w.Header().Get("HX-Trigger")), &events); err != nil {
		t.Fatalf("missing or invalid run notification (HTTP %d): %v", w.Code, err)
	}
	id := events[web.RunStartedEvent][web.RunFieldID]
	if id == "" {
		t.Fatal("run notification missing id")
	}
	awaitRun(t, s, id)
	return id
}

func awaitRun(t *testing.T, s *Server, id string) {
	t.Helper()

	for range 200 {
		if r, ok := s.runs.Get(id); ok && r.Done() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("run %q did not finish", id)
}

// formField posts a control the way the browser does, namespaced by its step.
func formField(step int, name string) string { return fieldName(fieldPrefix(step), name) }

// fixture is the smallest instance that still has something to write: a klyft
// whose submit calls a write request, behind a form with a required field.
func fixture() map[string]string {
	return map[string]string{
		"klyft.toml": `
title = "Test"

[api]
base_url = "UPSTREAM_URL"

[[credential]]
name = "token"
input = true
label = "Token"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.token }}"

[[sidebar]]
name = "Dash"
view = "dash"
`,
		"requests/read.toml": `
[send]
path = "/items"

[output]
items = "{{ response.data }}"
`,
		"requests/write.toml": `
[input]
target = { required = true }

[send]
method = "POST"
path = "/touch/{{ target }}"
`,
		"views/dash.toml": `
title = "Dash"

[[request]]
use = "read"

[[widget]]
type = "stat"
label = "Items"
value = "{{ len(items) }}"
`,
		"forms/pick.toml": `
[[element]]
name = "target"
type = "text"
label = "Target"

required = true

[output]
target = "{{ target }}"
`,
		"klyfts/flow.toml": `
title = "Flow"

[[step]]
title = "Pick"
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`,
	}
}

// nextStep posts both the current step and the Next button, then picks
// up the rendered step (possibly skipping hidden steps on the way).
func nextStep(t *testing.T, s *Server, path string, values url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	step, err := strconv.Atoi(values.Get(stepField))
	if err != nil {
		t.Fatal(err)
	}
	values.Add(stepField, strconv.Itoa(step+1))
	w := post(t, s, path, values, cookies...)
	carryDisplay(w.Body.String(), values)
	return w
}

// submitSteps walks the specified steps, including the generated review
// when present. Tests changing the form between steps use post directly.
func submitSteps(t *testing.T, s *Server, path string, values url.Values, steps ...int) *httptest.ResponseRecorder {
	t.Helper()
	w := post(t, s, path, values, unlocked())
	carryDisplay(w.Body.String(), values)
	for _, step := range steps {
		if values.Get(stepField) != strconv.Itoa(step) || !values.Has(shownField(step)) {
			t.Fatalf("missing display marker for %s step %d", path, step)
		}
		if !strings.Contains(w.Body.String(), `hx-post="`+path+`/submit"`) {
			w = nextStep(t, s, path, values, unlocked())
		}
	}
	return post(t, s, path+"/submit", values, unlocked())
}
