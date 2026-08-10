package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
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
func awaitSubmit(t *testing.T, s *Server, body string) string {
	t.Helper()

	// The running screen polls itself at /klyfts/<id>/run/<runID>.
	_, rest, found := strings.Cut(body, "/run/")
	if !found {
		t.Fatalf("the response is not a running screen, so no run was started")
	}
	raw, _, _ := strings.Cut(rest, `"`)
	id := strings.TrimSpace(raw)

	for range 200 {
		if r, ok := s.runs.Get(id); ok && r.Done() {
			return id
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("run %q did not finish", id)
	return ""
}

// awaitRun waits for one request's run to finish, for the paths that answer
// with a run id rather than a running screen.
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

[[element.validate]]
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
