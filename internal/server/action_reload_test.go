package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestKlyftKeepsConfigThroughValidationAndSubmission(t *testing.T) {
	for _, tc := range []struct {
		name, block string
		remove      bool
	}{
		{"validation", "/validate", false},
		{"submit", "/first", false},
		{"removed", "/first", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := &upstream{}
			var submitting atomic.Bool
			started, release := make(chan struct{}), make(chan struct{})
			up.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				up.mu.Lock()
				up.paths = append(up.paths, r.URL.Path)
				up.auth = append(up.auth, r.Header.Get("Authorization"))
				up.mu.Unlock()
				if submitting.Load() && r.URL.Path == tc.block {
					close(started)
					<-release
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			t.Cleanup(up.Close)
			files := fixture()
			files["klyfts/flow.toml"] = `
[[request]]
  [request.send]
  path="/validate"
[[request]]
use="check"
[[submit]]
  [submit.send]
  path="/first"
[[submit]]
use="second"
`
			files["requests/check.toml"] = "[send]\npath='/check/old'"
			files["requests/second.toml"] = `
[send]
method="POST"
path="/second/old"
[poll]
use="status"
interval="1ms"
until="{{ true }}"
`
			files["requests/status.toml"] = "[send]\npath='/status/old'"
			s := newServer(t, up, files)
			values := url.Values{}
			carryDisplay(get(t, s, "/klyfts/flow", unlocked()).Body.String(), values)
			submitting.Store(true)
			response := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				response <- post(t, s, "/klyfts/flow/submit", values, unlocked())
			}()
			func() {
				defer close(release)
				select {
				case <-started:
				case <-time.After(time.Second):
					t.Fatal("request did not start")
				}
				for _, name := range []string{"requests/second.toml", "requests/status.toml", "requests/check.toml", "klyft.toml", "klyfts/flow.toml"} {
					path := filepath.Join(s.root, name)
					source := strings.ReplaceAll(files[name], "/old", "/new")
					source = strings.ReplaceAll(source, upstreamPlaceholder, up.URL)
					source = strings.ReplaceAll(source, "Bearer ", "New ")
					if tc.remove && name == "requests/second.toml" {
						if err := os.Remove(path); err != nil {
							t.Fatal(err)
						}
						continue
					}
					if tc.remove && name == "klyfts/flow.toml" {
						source = "[[submit]]\nuse='check'"
					}
					if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.Reload(); err != nil {
					t.Fatal(err)
				}
			}()
			awaitSubmit(t, s, <-response)
			want := []string{"/validate", "/check/old", "/validate", "/check/old", "/first", "/second/old", "/status/old"}
			if got := up.calls(); !slices.Equal(got, want) {
				t.Errorf("calls %v, want %v", got, want)
			}
			if up.lastAuth() != "Bearer "+suppliedToken {
				t.Error("credential changed during submission")
			}
		})
	}
}

func TestInlineActionKeepsDateMethods(t *testing.T) {
	for _, tc := range []struct{ expr, want string }{
		{"stamp.Unix()", "3600"},
		{"meeting.Format('MST')", "XYZ"},
		{"midnight.Hour()", "0"},
		{"details.times[0].Unix()", "3600"},
		{"details.age.Minutes()", "10"},
		{"type(details.raw)", "string"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			files := fixture()
			files["views/dash.toml"] = `
[[compute]]
stamp="{{ date('1970-01-01T01:00:00Z') }}"
meeting="{{ date('1970-01-01 XYZ', '2006-01-02 MST') }}"
midnight="{{ date('1970-01-01 CET', '2006-01-02 MST') }}"
details="{{ {times: [stamp], age: duration('10m'), raw: '1970-01-01T01:00:00Z'} }}"
[[widget]]
type="text"
value="Captured {{ ` + tc.expr + ` }}"
[[widget]]
type="button"
label="Send"
  [widget.send]
  path="/send/{{ ` + tc.expr + ` }}"
`
			up := newUpstream(t)
			s := newServer(t, up, files)
			body := get(t, s, "/views/dash", unlocked()).Body.String()
			if !strings.Contains(body, "Captured "+tc.want) {
				t.Fatalf("missing rendered value %q", tc.want)
			}
			awaitRun(t, s, startDashboardAction(t, s))
			if calls := up.calls(); !slices.Equal(calls, []string{"/send/" + tc.want}) {
				t.Fatalf("calls %v, want /send/%s", calls, tc.want)
			}
		})
	}
}
