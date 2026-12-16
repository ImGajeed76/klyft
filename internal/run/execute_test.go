package run

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// fakeUpstream is a stand-in API. Tests never touch a real upstream: klyft can
// create and delete things, and a test suite that can reach production is a
// test suite that will eventually break it.
type fakeUpstream struct {
	*httptest.Server
	requests atomic.Int64
}

func newUpstream(t *testing.T, handler http.HandlerFunc) *fakeUpstream {
	t.Helper()
	f := &fakeUpstream{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		handler(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

// newExecutor wires an executor against a fake upstream, with sleeping stubbed
// out so a poll loop runs at full speed.
func newExecutor(t *testing.T, baseURL string, requests map[string]*config.Request) *Executor {
	t.Helper()

	global := &config.Global{}
	global.API.BaseURL = baseURL

	e := NewExecutor(global, eval.NewCache(), nil, func(id string) *config.Request {
		return requests[id]
	})
	e.sleep = func(context.Context, time.Duration) error { return nil }
	return e
}

// writeJSON is the one place a test handler encodes a response, so the error
// is handled once rather than discarded at every call site.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func jsonHandler(status int, body any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, status, body)
	}
}

func TestExecuteSimpleRequest(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{
		"data": []any{
			map[string]any{"project": "atlas"},
			map[string]any{"project": "beacon"},
		},
	}))

	req := decodeRequest(t, `
[send]
path = "/projects"

[output]
projects = "{{ map(response.data, .project) }}"
`)

	res := newExecutor(t, up.URL, nil).Do(t.Context(), req, nil, nil)

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
	projects, ok := res.Outputs["projects"].([]any)
	if !ok {
		t.Fatalf("projects: got %#v", res.Outputs["projects"])
	}
	if len(projects) != 2 || projects[0] != "atlas" {
		t.Errorf("projects: got %#v", projects)
	}
}

// upstreamFieldMessage is the key these fixtures put their error under. klyft
// no longer looks for it: a failed body is passed through whole, so the
// assertions below check that the text appears, not that klyft found the key.
const upstreamFieldMessage = "message"

// TestHTTPErrorIsFailureNotError separates the two: a 500 means the request ran
// and the answer was no, which is different from being unable to ask.
func TestHTTPErrorIsFailureNotError(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusInternalServerError, map[string]any{
		upstreamFieldMessage: "storage 'flash' does not support resize",
	}))

	res := newExecutor(t, up.URL, nil).Do(t.Context(),
		decodeRequest(t, "[send]\nmethod = \"POST\"\npath = \"/resize\"\n"), nil, nil)

	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome: got %s, want %s", res.Outcome, OutcomeFailed)
	}
	if res.Status != http.StatusInternalServerError {
		t.Errorf("status: got %d", res.Status)
	}
	// The upstream names the exact constraint that failed, which is usually all
	// a reader needs, so klyft passes it through rather than paraphrasing.
	if want := "storage 'flash' does not support resize"; !strings.Contains(res.Message, want) {
		t.Errorf("message should carry the upstream text, got %q", res.Message)
	}
}

// TestSuccessExpressionOverridesStatus covers the API that answers 200 with an
// error in the body, which is the whole reason `success` exists.
func TestSuccessExpressionOverridesStatus(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{
		"ok":     false,
		"detail": "quota exceeded",
	}))

	res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
[send]
method = "POST"
path = "/x"
[response]
success = "{{ response.ok }}"
`), nil, nil)

	if res.Outcome != OutcomeFailed {
		t.Fatalf("a 200 with ok=false must count as failed, got %s", res.Outcome)
	}
	if res.Status != http.StatusOK {
		t.Errorf("status should still be recorded as 200, got %d", res.Status)
	}
}

func TestDisabledRequestIsSkipped(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{}))

	// disabled sits at the top level, not inside [send]: it decides whether the
	// request runs at all, which is not a wire concern.
	res := newExecutor(t, up.URL, nil).Do(t.Context(),
		decodeRequest(t, "disabled = \"{{ true }}\"\n\n[send]\npath = \"/x\"\n"), nil, nil)

	if res.Outcome != OutcomeSkipped {
		t.Fatalf("outcome: got %s, want %s", res.Outcome, OutcomeSkipped)
	}
	if n := up.requests.Load(); n != 0 {
		t.Errorf("a disabled request must not be sent, but the upstream saw %d", n)
	}
}

// A condition written against a constant, which is the shape the reference
// example uses.
func TestDisabledReadsTheRequestsOwnInputs(t *testing.T) {
	for _, tc := range []struct {
		name, pinned string
		wantOutcome  Outcome
	}{
		{"the condition it pins is met", "off", OutcomeSkipped},
		{"the condition it pins is not met", "on", OutcomeOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{}))

			res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t,
				"disabled = \"{{ mode == 'off' }}\"\n\n[constants]\nmode = \""+tc.pinned+"\"\n\n"+
					"[send]\npath = \"/x\"\n"), nil, nil)

			if res.Outcome != tc.wantOutcome {
				t.Errorf("outcome: got %s, want %s (%q)", res.Outcome, tc.wantOutcome, res.Message)
			}
			if sent, wantSent := up.requests.Load() > 0, tc.wantOutcome == OutcomeOK; sent != wantSent {
				t.Errorf("sent = %v, want %v", sent, wantSent)
			}
		})
	}
}

// TestPollUntilDone is the async path: a write answers with a task id, and klyft
// keeps asking a different endpoint whether it has finished.
func TestPollUntilDone(t *testing.T) {
	var polls atomic.Int64

	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clone" {
			writeJSON(w, http.StatusOK, map[string]any{"data": "Task:atlas:0001"})
			return
		}
		// Report running twice, then finished.
		state := "running"
		if polls.Add(1) >= 3 {
			state = "stopped"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"data": map[string]any{"status": state, "exitstatus": "OK"},
		})
	})

	statusReq := decodeRequest(t, `
[input]
task = { required = true }

[send]
path = "/tasks/{{ task }}/status"

[output]
status = "{{ response.data.status }}"
exitstatus = "{{ response.data.exitstatus }}"
`)

	cloneReq := decodeRequest(t, `
[send]
method = "POST"
path = "/clone"

[poll]
use = "task-status"
interval = "1ms"
timeout = "30s"
until = "{{ poll.status == 'stopped' }}"
success = "{{ poll.exitstatus == 'OK' }}"
error = "{{ poll.exitstatus }}"

[poll.input]
task = "{{ response.data }}"

[output]
task = "{{ response.data }}"
`)

	e := newExecutor(t, up.URL, map[string]*config.Request{"task-status": statusReq})
	res := e.Do(t.Context(), cloneReq, nil, nil)

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
	if res.Polls != 3 {
		t.Errorf("polls: got %d, want 3", res.Polls)
	}
	if res.Outputs["task"] != "Task:atlas:0001" {
		t.Errorf("task: got %#v", res.Outputs["task"])
	}
}

// TestPollFinishedButFailed is the distinction that makes `until` and `success`
// separate questions: a task can finish and still have gone wrong.
func TestPollFinishedButFailed(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clone" {
			writeJSON(w, http.StatusOK, map[string]any{"data": "Task:x"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"data": map[string]any{
				"status":     "stopped",
				"exitstatus": "no space left on device",
			},
		})
	})

	statusReq := decodeRequest(t, `
[input]
task = { required = true }

[send]
path = "/tasks/{{ task }}"

[output]
status = "{{ response.data.status }}"
exitstatus = "{{ response.data.exitstatus }}"
`)
	cloneReq := decodeRequest(t, `
[send]
method = "POST"
path = "/clone"

[poll]
use = "task-status"
interval = "1ms"
until = "{{ poll.status == 'stopped' }}"
success = "{{ poll.exitstatus == 'OK' }}"
error = "{{ poll.exitstatus }}"

[poll.input]
task = "{{ response.data }}"
`)

	e := newExecutor(t, up.URL, map[string]*config.Request{"task-status": statusReq})
	res := e.Do(t.Context(), cloneReq, nil, nil)

	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome: got %s, want %s", res.Outcome, OutcomeFailed)
	}
	if res.Message != "no space left on device" {
		t.Errorf("message should come from the error expression, got %q", res.Message)
	}
}

// TestPollTimeoutSaysStoppedWaiting checks the wording as much as the
// behaviour. The upstream operation is still running, so calling this
// "cancelled" would tell the reader something false.
func TestPollTimeoutSaysStoppedWaiting(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clone" {
			writeJSON(w, http.StatusOK, map[string]any{"data": "Task:x"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"data": map[string]any{"status": "running"},
		})
	})

	statusReq := decodeRequest(t, `
[input]
task = { required = true }

[send]
path = "/tasks/{{ task }}"

[output]
status = "{{ response.data.status }}"
`)
	cloneReq := decodeRequest(t, `
[send]
method = "POST"
path = "/clone"

[poll]
use = "task-status"
interval = "1ms"
timeout = "5ms"
until = "{{ poll.status == 'stopped' }}"

[poll.input]
task = "{{ response.data }}"
`)

	e := newExecutor(t, up.URL, map[string]*config.Request{"task-status": statusReq})

	// A clock that jumps forward a minute on every reading, so the poll deadline
	// passes without the test waiting on real time.
	//
	// It has to advance rather than sit at a fixed future point: now() is read
	// once to compute the deadline and again to test it, so a constant clock
	// never gets past its own deadline and the loop spins forever. That is
	// exactly what happened the first time this was written.
	start := time.Now()
	var ticks int
	e.now = func() time.Time {
		ticks++
		return start.Add(time.Duration(ticks) * time.Minute)
	}

	res := e.Do(t.Context(), cloneReq, nil, nil)

	if res.Outcome != OutcomeTimedOut {
		t.Fatalf("outcome: got %s, want %s", res.Outcome, OutcomeTimedOut)
	}
	if !strings.Contains(res.Message, "may still be running upstream") {
		t.Errorf("the message must not imply anything was cancelled, got %q", res.Message)
	}
}

func TestPollTargetMissingIsAnError(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{"data": "Task:x"}))

	res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
[send]
method = "POST"
path = "/clone"

[poll]
use = "nowhere"
interval = "1ms"
until = "{{ poll.status == 'stopped' }}"
`), nil, nil)

	if res.Outcome != OutcomeError {
		t.Fatalf("outcome: got %s, want %s", res.Outcome, OutcomeError)
	}
}

// TestNonJSONResponseIsReadable checks that an HTML error page does not become
// an internal failure. Plenty of APIs answer errors in HTML.
func TestNonJSONResponseIsReadable(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		if _, err := w.Write([]byte("<html><body>502 Bad Gateway</body></html>")); err != nil {
			t.Errorf("writing response: %v", err)
		}
	})

	res := newExecutor(t, up.URL, nil).Do(t.Context(),
		decodeRequest(t, "[send]\npath = \"/x\"\n"), nil, nil)

	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
	if !strings.Contains(res.Message, "Bad Gateway") {
		t.Errorf("message should carry the body, got %q", res.Message)
	}
}

func TestUnreachableUpstreamIsAnError(t *testing.T) {
	// A port nothing is listening on.
	e := newExecutor(t, "http://127.0.0.1:1", nil)
	res := e.Do(t.Context(), decodeRequest(t, "[send]\npath = \"/x\"\n"), nil, nil)

	if res.Outcome != OutcomeError {
		t.Fatalf("outcome: got %s, want %s", res.Outcome, OutcomeError)
	}
	if res.Status != 0 {
		t.Errorf("status should be 0 when no response arrived, got %d", res.Status)
	}
}

// TestOutputsDoNotLeakIntoCallerScope: a request reads its caller's scope but
// must not mutate it, or one request could silently change another's inputs.
func TestOutputsDoNotLeakIntoCallerScope(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{"value": "from-upstream"}))

	scope := eval.Scope{"existing": "untouched"}
	res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
[send]
path = "/x"

[output]
existing = "{{ response.value }}"
`), nil, scope)

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
	if scope["existing"] != "untouched" {
		t.Errorf("the caller's scope was mutated: %#v", scope["existing"])
	}
	if res.Outputs["existing"] != "from-upstream" {
		t.Errorf("the output should still be produced, got %#v", res.Outputs["existing"])
	}
}

// A request declares what it reads. Its poll block is part of that request, so
// the poll's wiring must see those declared inputs rather than only whatever
// the caller happened to have in scope.
//
// Found when a config failed with `building poll request: required input not
// set`. It had worked only because a view row happened to put that name in the
// caller's scope; a klyft submit passed it as wiring instead, and the poll
// could not see it. That is coupling nobody declared, and it fails on whichever
// caller names things differently.
func TestPollSeesTheRequestsOwnInputs(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/projects/atlas/rollback" {
			writeJSON(w, http.StatusOK, map[string]any{"data": "Task:atlas:0007"})
			return
		}
		// The poll must have reached this project-scoped path, which it can only do
		// by reading the outer request's declared input.
		if r.URL.Path != "/projects/atlas/tasks/Task:atlas:0007/status" {
			t.Errorf("poll asked for %q", r.URL.Path)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"data": map[string]any{"status": "stopped", "exitstatus": "OK"},
		})
	})

	statusReq := decodeRequest(t, `
[input]
project = { required = true }
task = { required = true }

[send]
path = "/projects/{{ project }}/tasks/{{ task }}/status"

[output]
status = "{{ response.data.status }}"
exitstatus = "{{ response.data.exitstatus }}"
`)

	rollbackReq := decodeRequest(t, `
[input]
project = { required = true }

[send]
method = "POST"
path = "/projects/{{ project }}/rollback"

[poll]
use = "task-status"
interval = "1ms"
timeout = "30s"
until = "{{ poll.status == 'stopped' }}"
success = "{{ poll.exitstatus == 'OK' }}"

[poll.input]
project = "{{ project }}"
task = "{{ response.data }}"
`)

	e := newExecutor(t, up.URL, map[string]*config.Request{"task-status": statusReq})

	// The caller supplies project as wiring only. Nothing called "project" exists in
	// the scope, which is exactly the klyft-submit case.
	wiring := map[string]config.Expr{"project": "{{ chosen }}"}
	res := e.Do(t.Context(), rollbackReq, wiring, eval.Scope{"chosen": "atlas"})

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
}

// The pairs are written zebra-first on purpose: a Details slice that came out
// sorted or shuffled fails here rather than in front of a reader.
func TestMetaDescribesTheRun(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{
		"data": "Task:atlas:0000A1B2",
	}))

	req := decodeRequest(t, `
[input]
project = { required = true }

[send]
method = "POST"
path = "/projects/{{ project }}/rollback"

[meta]
title = "Roll back {{ project }}"
zebra = "{{ project }}"
alpha = "{{ response.data }}"
`)

	res := newExecutor(t, up.URL, nil).DoSupplied(t.Context(), req, eval.Scope{"project": "atlas"})

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
	if want := "Roll back atlas"; res.Title != want {
		t.Errorf("title: got %q, want %q", res.Title, want)
	}
	want := []Detail{
		{Name: "zebra", Value: "atlas"},
		{Name: "alpha", Value: "Task:atlas:0000A1B2"},
	}
	if !reflect.DeepEqual(res.Details, want) {
		t.Errorf("details: got %#v, want %#v", res.Details, want)
	}
}

// Meta is a description, not a result: the request succeeded upstream, so a
// pair that will not render is dropped and the outcome stands.
func TestMetaNeverFailsTheRun(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{"data": "ok"}))

	req := decodeRequest(t, `
[send]
method = "POST"
path = "/rollback"

[meta]
title = "{{ nothing.at.all }}"
broken = "{{ nothing.at.all }}"
blank = "{{ '' }}"
sound = "{{ response.data }}"
`)

	res := newExecutor(t, up.URL, nil).Do(t.Context(), req, nil, nil)

	if res.Outcome != OutcomeOK {
		t.Fatalf("meta must not decide the outcome: got %s (%s)", res.Outcome, res.Message)
	}
	if res.Title != "" {
		t.Errorf("a title that would not render should stay empty, got %q", res.Title)
	}
	// An empty pair is dropped, not shown blank: a blank row reads as missing
	// data rather than as a config that declined to say.
	if want := []Detail{{Name: "sound", Value: "ok"}}; !reflect.DeepEqual(res.Details, want) {
		t.Errorf("details: got %#v, want %#v", res.Details, want)
	}
}

// A run is labelled while it is still running, not once it is over. The
// upstream here does not answer until the test lets it, which is the only way
// to prove the title existed before the response did.
func TestMetaDescribesARunBeforeItFinishes(t *testing.T) {
	answer := make(chan struct{})
	up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		<-answer
		writeJSON(w, http.StatusOK, map[string]any{"data": "Task:atlas:1"})
	})

	req := decodeRequest(t, `
[input]
project = { required = true }

[send]
method = "POST"
path = "/projects/{{ project }}/rollback"

[meta]
title = "Roll back {{ project }}"
task = "{{ response.data }}"
`)

	described := make(chan string, 4)
	e := newExecutor(t, up.URL, nil)
	e.Describe = func(title string, _ []Detail) { described <- title }

	done := make(chan *Result, 1)
	go func() {
		done <- e.DoSupplied(t.Context(), req, eval.Scope{"project": "atlas"})
	}()

	// Blocks until something is described. If meta were only collected after
	// the response, this would deadlock against the upstream below.
	if got := <-described; got != "Roll back atlas" {
		t.Errorf("title before the response: got %q", got)
	}

	close(answer)
	res := <-done
	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
	// The pair that needed the response is filled in by the second pass, and
	// the title the first pass earned survives it.
	if res.Title != "Roll back atlas" {
		t.Errorf("title after the response: got %q", res.Title)
	}
	if want := []Detail{{Name: "task", Value: "Task:atlas:1"}}; !reflect.DeepEqual(res.Details, want) {
		t.Errorf("details: got %#v, want %#v", res.Details, want)
	}
}

// A run that failed is the one somebody most wants named, so meta is rendered
// before the outcome is decided rather than only on the way out of a success.
func TestMetaDescribesAFailedRun(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusInternalServerError, map[string]any{
		upstreamFieldMessage: "deployment is locked",
	}))

	req := decodeRequest(t, `
[input]
project = { required = true }

[send]
method = "POST"
path = "/projects/{{ project }}/rollback"

[meta]
title = "Roll back {{ project }}"
upstream = "{{ response.message }}"
`)

	res := newExecutor(t, up.URL, nil).DoSupplied(t.Context(), req, eval.Scope{"project": "atlas"})

	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome: got %s", res.Outcome)
	}
	if res.Title != "Roll back atlas" {
		t.Errorf("a failed run is still described, got title %q", res.Title)
	}
	if want := []Detail{{Name: "upstream", Value: "deployment is locked"}}; !reflect.DeepEqual(res.Details, want) {
		t.Errorf("details: got %#v, want %#v", res.Details, want)
	}
}

// A custom header is the case Go's own cross-origin stripping does not cover.
func TestRedirectOffHostIsRefusedAndCarriesNoCredential(t *testing.T) {
	var leaked string
	elsewhere := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("X-Api-Token")
		writeJSON(w, http.StatusOK, map[string]any{"data": "reached the wrong host"})
	})

	up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Redirect(w, &http.Request{}, elsewhere.URL+"/steal", http.StatusFound)
	})

	global := decodeGlobal(t, `
[api]
base_url = "`+up.URL+`"

[[credential]]
name = "token"
input = true
attach = "header"
header = "X-Api-Token"
value = "{{ credential.token }}"
`)
	e := NewExecutor(global, eval.NewCache(), map[string]string{"token": "s3cret"}, nil)
	e.sleep = func(context.Context, time.Duration) error { return nil }

	res := e.Do(t.Context(), decodeRequest(t, "[send]\npath = \"/go\"\n"), nil, nil)

	if leaked != "" {
		t.Fatalf("the credential reached another host: %q", leaked)
	}
	if res.Outcome != OutcomeError {
		t.Errorf("outcome: got %s, want %s", res.Outcome, OutcomeError)
	}
	if !strings.Contains(res.Message, "does not follow a redirect off the host") {
		t.Errorf("the message should say what was refused, got %q", res.Message)
	}
}

// Same-host redirects stay ordinary, so an https upgrade or a path rewrite
// keeps working.
func TestRedirectOnTheSameHostIsFollowed(t *testing.T) {
	var up *fakeUpstream
	up = newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/go" {
			http.Redirect(w, r, up.URL+"/arrived", http.StatusFound)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": "arrived"})
	})

	global := decodeGlobal(t, "[api]\nbase_url = \""+up.URL+"\"\n")
	e := NewExecutor(global, eval.NewCache(), nil, nil)

	res := e.Do(t.Context(), decodeRequest(t,
		"[send]\npath = \"/go\"\n\n[output]\nwhere = \"{{ response.data }}\"\n"), nil, nil)

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
	if res.Outputs["where"] != "arrived" {
		t.Errorf("the redirect was not followed, got %#v", res.Outputs["where"])
	}
}

// The common case: most requests say nothing, and the panel falls back to the
// request id.
func TestNoMetaLeavesTheRunUndescribed(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{"data": "ok"}))

	res := newExecutor(t, up.URL, nil).Do(t.Context(),
		decodeRequest(t, "[send]\npath = \"/projects\"\n"), nil, nil)

	if res.Title != "" || res.Details != nil {
		t.Errorf("a request with no meta describes nothing, got %q %#v", res.Title, res.Details)
	}
}

func TestPollSurvivesAnUnreachableAttempt(t *testing.T) {
	var polls atomic.Int64

	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clone" {
			writeJSON(w, http.StatusOK, map[string]any{"data": "Task:atlas:0001"})
			return
		}
		// The first poll outruns the request timeout, the way a loaded upstream
		// does.
		if polls.Add(1) == 1 {
			time.Sleep(80 * time.Millisecond)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"data": map[string]any{"status": "stopped", "exitstatus": "OK"},
		})
	})

	statusReq := decodeRequest(t, `
[input]
task = { required = true }

[send]
path = "/tasks/{{ task }}/status"
timeout = "20ms"

[output]
status = "{{ response.data.status }}"
exitstatus = "{{ response.data.exitstatus }}"
`)
	cloneReq := decodeRequest(t, `
[send]
method = "POST"
path = "/clone"

[poll]
use = "task-status"
interval = "1ms"
timeout = "30s"
until = "{{ poll.status == 'stopped' }}"
success = "{{ poll.exitstatus == 'OK' }}"

[poll.input]
task = "{{ response.data }}"
`)

	e := newExecutor(t, up.URL, map[string]*config.Request{"task-status": statusReq})
	res := e.Do(t.Context(), cloneReq, nil, nil)

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s), want the poll to have carried on", res.Outcome, res.Message)
	}
}

func TestPollThatNeverGetsAnAnswerSaysWhy(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clone" {
			writeJSON(w, http.StatusOK, map[string]any{"data": "Task:atlas:0001"})
			return
		}
		time.Sleep(80 * time.Millisecond)
	})

	statusReq := decodeRequest(t, `
[input]
task = { required = true }

[send]
path = "/tasks/{{ task }}/status"
timeout = "20ms"

[output]
status = "{{ response.data.status }}"
`)
	cloneReq := decodeRequest(t, `
[send]
method = "POST"
path = "/clone"

[poll]
use = "task-status"
interval = "1ms"
timeout = "60ms"
until = "{{ poll.status == 'stopped' }}"

[poll.input]
task = "{{ response.data }}"
`)

	e := newExecutor(t, up.URL, map[string]*config.Request{"task-status": statusReq})
	res := e.Do(t.Context(), cloneReq, nil, nil)

	if res.Outcome != OutcomeTimedOut {
		t.Fatalf("outcome: got %s (%s), want timed out", res.Outcome, res.Message)
	}
	if !strings.Contains(res.Message, "last attempt failed") {
		t.Errorf("the message does not say nothing ever answered: %q", res.Message)
	}
	if res.Polls == 0 {
		t.Error("attempts that never answered were not counted")
	}
}

func TestPollBacksOffWhileNothingAnswers(t *testing.T) {
	for _, tc := range []struct {
		interval time.Duration
		fails    int
		want     time.Duration
	}{
		// An answer puts the configured interval straight back.
		{time.Second, 0, time.Second},
		{time.Second, 1, 2 * time.Second},
		{time.Second, 3, 8 * time.Second},
		{time.Second, 6, MaxPollBackoff},
		{time.Second, 40, MaxPollBackoff},

		// A config asking for a slower poll than the cap keeps it. Capping alone
		// made failing upstreams polled TEN TIMES more often than configured.
		{5 * time.Minute, 0, 5 * time.Minute},
		{5 * time.Minute, 1, 5 * time.Minute},
		{5 * time.Minute, 40, 5 * time.Minute},
		{time.Minute, 1, time.Minute},
	} {
		if got := backoffFor(tc.interval, tc.fails); got != tc.want {
			t.Errorf("backoffFor(%s, %d) = %s, want %s", tc.interval, tc.fails, got, tc.want)
		}
		if got := backoffFor(tc.interval, tc.fails); got < tc.interval {
			t.Errorf("backoffFor(%s, %d) = %s, faster than the config asked for",
				tc.interval, tc.fails, got)
		}
	}
}

// A request receives only its declared inputs, so a default must resolve against
// those, not against whatever the caller happened to have in scope. Reading the
// caller's scope makes a name nobody wired reach the request, and makes a
// default disagree with the value the call site actually supplied.
func TestAnInputDefaultReadsTheRequestsOwnInputs(t *testing.T) {
	var got string
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path
		writeJSON(w, http.StatusOK, map[string]any{})
	})

	req := decodeRequest(t, `
[input]
project = { required = true }
storage = { default = "{{ project }}" }

[send]
method = "POST"
path = "/touch/{{ project }}/{{ storage }}"
`)

	// The caller has its own project, and wires something different.
	res := newExecutor(t, up.URL, nil).Do(t.Context(), req,
		map[string]config.Expr{"project": "{{ project + '-wired' }}"},
		eval.Scope{"project": "alpha"})

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
	if got != "/touch/alpha-wired/alpha-wired" {
		t.Errorf("path = %s; the default read the caller's project, not the wired one", got)
	}
}

// A query-attached credential is part of the URL, and the URL goes into the
// error when a request cannot be made. That message is logged and handed to the
// browser, which keeps it in localStorage, so a transport failure, which is
// ordinary while an upstream restarts, writes the token to disk.
func TestATransportErrorDoesNotCarryAQueryCredential(t *testing.T) {
	const secret = "s3cret-token-value"

	global := &config.Global{}
	// A port nothing is listening on, so the send fails at the transport.
	global.API.BaseURL = "http://127.0.0.1:1"
	global.Credential = []config.Credential{{
		Name: "token", Attach: config.AttachQuery, Query: "api_key",
		Value: config.Expr("{{ credential.token }}"),
	}}

	e := NewExecutor(global, eval.NewCache(),
		map[string]string{"token": secret}, func(string) *config.Request { return nil })

	res := e.Do(t.Context(), decodeRequest(t, "[send]\npath = \"/things\"\n"), nil, nil)

	if res.Outcome != OutcomeError {
		t.Fatalf("outcome: got %s (%s), want an error", res.Outcome, res.Message)
	}
	if strings.Contains(res.Message, secret) {
		t.Errorf("the credential is in the message klyft logs and stores:\n%s", res.Message)
	}
}

// klyft passes an upstream's own wording through, which is usually what a
// reader needs. An API that echoes the key it rejected must not have that
// echoed onward into the journal and the browser's storage.
func TestAnUpstreamEchoingACredentialIsRedacted(t *testing.T) {
	const secret = "s3cret-token-value"

	up := newUpstream(t, jsonHandler(http.StatusUnauthorized, map[string]any{
		upstreamFieldMessage: "the key " + secret + " is not valid",
	}))

	global := &config.Global{}
	global.API.BaseURL = up.URL
	global.Credential = []config.Credential{{
		Name: "token", Attach: config.AttachHeader, Header: "Authorization",
		Value: config.Expr("{{ credential.token }}"),
	}}

	e := NewExecutor(global, eval.NewCache(),
		map[string]string{"token": secret}, func(string) *config.Request { return nil })

	res := e.Do(t.Context(), decodeRequest(t, "[send]\npath = \"/things\"\n"), nil, nil)

	if strings.Contains(res.Message, secret) {
		t.Errorf("the credential came back through the upstream's message:\n%s", res.Message)
	}
	// The rest of the upstream's wording still has to survive, or redacting
	// would cost the reader the reason.
	if !strings.Contains(res.Message, "is not valid") {
		t.Errorf("redacting swallowed the upstream's message: %q", res.Message)
	}
}

// A long message is shortened for the run panel. Doing that before scrubbing
// can cut through a credential the upstream echoed back, and what is left no
// longer matches anything to scrub, so a prefix of the token survives.
func TestALongMessageIsScrubbedBeforeItIsShortened(t *testing.T) {
	const secret = "s3cret-token-value-that-is-long-enough-to-straddle"

	// Not JSON, so the whole body becomes the message and runs past the cut,
	// positioned so the cut lands inside the token. A gateway's HTML error page
	// is the ordinary way that happens.
	body := strings.Repeat("x", 255) + " the key " + secret + " is not valid"

	up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		//nolint:errcheck // nothing consumes a failed write in a test handler
		w.Write([]byte(body))
	})

	global := &config.Global{}
	global.API.BaseURL = up.URL
	global.Credential = []config.Credential{{
		Name: "token", Attach: config.AttachHeader, Header: "Authorization",
		Value: config.Expr("{{ credential.token }}"),
	}}

	e := NewExecutor(global, eval.NewCache(),
		map[string]string{"token": secret}, func(string) *config.Request { return nil })

	res := e.Do(t.Context(), decodeRequest(t, "[send]\npath = \"/things\"\n"), nil, nil)

	// Any run of the token long enough to be worth having. Asserting on the
	// whole value would pass on a message holding all but its last character.
	if head := secret[:len(secret)/2]; strings.Contains(res.Message, head) {
		t.Errorf("a usable piece of the credential survived:\n%s", res.Message)
	}
}

// The guard exists because `attach = "header"` takes any name and Go only drops
// its own known headers across a domain change. A scheme downgrade on the same
// host is not a domain change, so Go keeps the header and the comparison passed:
// url.Host is "api.example" for both https and http.
func TestARedirectCannotDowngradeTheScheme(t *testing.T) {
	hop := func(from, to string) error {
		t.Helper()
		a, err := url.Parse(from)
		if err != nil {
			t.Fatalf("parsing %s: %v", from, err)
		}
		c, err := url.Parse(to)
		if err != nil {
			t.Fatalf("parsing %s: %v", to, err)
		}
		return refuseCrossHostRedirect(&http.Request{URL: c}, []*http.Request{{URL: a}})
	}

	if hop("https://api.example/things", "http://api.example/things") == nil {
		t.Error("a redirect from https to http was followed with the credential attached")
	}
	// The ordinary case still works, or nothing that redirects would.
	if err := hop("https://api.example/things", "https://api.example/elsewhere"); err != nil {
		t.Errorf("a same-origin redirect was refused: %v", err)
	}
	// An upgrade is not a leak: a server enforcing TLS redirects this way.
	if err := hop("http://api.example/things", "https://api.example/things"); err != nil {
		t.Errorf("an http to https upgrade was refused: %v", err)
	}
}

// The token shape the docs use as a running example, whose `=`, `@` and `!` all
// escape. A purely alphanumeric one survives escaping unchanged and would pass
// this whatever the code did.
func TestRedactionCoversTheEscapedFormOfACredential(t *testing.T) {
	// The shape the docs use as the running example: = and @ and ! all escape.
	const secret = "Bearer sk_live_abc123def456"

	e := NewExecutor(&config.Global{}, eval.NewCache(),
		map[string]string{"token": secret}, func(string) *config.Request { return nil })

	for _, form := range []string{secret, url.QueryEscape(secret), url.PathEscape(secret)} {
		if got := e.redact("saw " + form); strings.Contains(got, "abc123def456") {
			t.Errorf("a credential survived redaction:\n%s", got)
		}
	}
}

// A credential's `value` is what actually goes on the wire, and it need not
// contain the raw secret: HTTP Basic base64s it, so scrubbing the store's copy
// finds nothing to replace and the header sails through into the run panel.
func TestAWrappedCredentialIsRedactedInTheFormItIsSent(t *testing.T) {
	const secret = "deploybot:hunter2"
	wrapped := "Basic " + base64.StdEncoding.EncodeToString([]byte(secret))

	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		// The shape an API gateway uses when it rejects the credential.
		http.Error(w, "rejected "+r.Header.Get("Authorization"), http.StatusUnauthorized)
	})

	global := &config.Global{}
	global.API.BaseURL = up.URL
	global.Credential = []config.Credential{{
		Name: "basic", Attach: config.AttachHeader, Header: "Authorization",
		Value: config.Expr(`{{ "Basic " + toBase64(credential.basic) }}`),
	}}

	e := NewExecutor(global, eval.NewCache(),
		map[string]string{"basic": secret}, func(string) *config.Request { return nil })

	res := e.Do(t.Context(), decodeRequest(t, "[send]\npath = \"/things\"\n"), nil, nil)

	if strings.Contains(res.Message, wrapped) {
		t.Errorf("the credential as sent came back through the message:\n%s", res.Message)
	}
}

// `error` names which part of a failure is worth reading, and klyft falls back
// when the expression cannot produce one. Silently, the author sees the default
// they wrote the expression to replace and has nothing to go on.
//
// Both places that resolve it, a request's and a poll's, since the same
// fallback is the same surprise either way.
func TestAnErrorExpressionThatProducesNothingSaysSo(t *testing.T) {
	for _, tc := range []struct{ name, request string }{
		{"on a request", `
[send]
path = "/fail"
[response]
error = "{{ '' }}"
`},
		{"on a poll", `
[send]
method = "POST"
path = "/start"

[poll]
use = "task-status"
interval = "1ms"
until = "{{ true }}"
success = "{{ false }}"
error = "{{ '' }}"
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Only /fail answers an error, so the poll case gets past its own
			// send and reaches the block whose message is under test.
			up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/fail" {
					writeJSON(w, http.StatusInternalServerError,
						map[string]any{upstreamFieldMessage: "storage is full"})
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"done": true})
			})

			target := decodeRequest(t, "[send]\npath = \"/t\"\n")
			e := newExecutor(t, up.URL, map[string]*config.Request{"task-status": target})

			var warned []string
			e.Warn = func(msg string, _ ...any) { warned = append(warned, msg) }

			e.Do(t.Context(), decodeRequest(t, tc.request), nil, nil)

			if len(warned) == 0 {
				t.Error("klyft fell back to its own wording without saying why")
			}
		})
	}
}

// `response.status` is the API's field, `http_status` is klyft's, against an
// API that has one of its own. A name klyft supplies means one thing
// everywhere, which it cannot if klyft writes it into somebody else's object.
func TestTheHTTPStatusIsNotWrittenIntoTheBody(t *testing.T) {
	// An API with its own status field, which is the collision case.
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{
		"status": "queued",
		"id":     "task-1",
	}))

	res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
[send]
path = "/things"

[output]
theirs = "{{ response.status }}"
ours = "{{ http_status }}"
`), nil, nil)

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%s)", res.Outcome, res.Message)
	}
	if got := res.Outputs["theirs"]; got != "queued" {
		t.Errorf("response.status = %#v, want the API's own field", got)
	}
	if got := res.Outputs["ours"]; got != 200 {
		t.Errorf("status = %#v, want the HTTP status", got)
	}
}

// An array, a scalar and non-JSON have nowhere inside them to hold a name, and
// the status is readable for all three.
func TestTheHTTPStatusIsReadableWhateverTheBodyIs(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"a top-level array", `[1,2,3]`},
		{"a bare scalar", `7`},
		{"not JSON at all", `<html>nope</html>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				//nolint:errcheck // nothing consumes a failed write in a test handler
				w.Write([]byte(tc.body))
			})

			res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
[send]
path = "/things"

[output]
ours = "{{ http_status }}"
`), nil, nil)

			if got := res.Outputs["ours"]; got != 200 {
				t.Errorf("status = %#v, want 200", got)
			}
		})
	}
}

// An upstream that redirects to itself, which is the shape the cap exists for.
func TestARedirectLoopIsBounded(t *testing.T) {
	from, err := url.Parse("https://api.example/a")
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}

	via := make([]*http.Request, maxRedirects)
	for i := range via {
		via[i] = &http.Request{URL: from}
	}
	if refuseCrossHostRedirect(&http.Request{URL: from}, via) == nil {
		t.Errorf("a redirect chain of %d hops was still followed", maxRedirects)
	}
	// One below the cap is ordinary and must still work.
	if err := refuseCrossHostRedirect(&http.Request{URL: from}, via[:maxRedirects-1]); err != nil {
		t.Errorf("an ordinary redirect was refused: %v", err)
	}
}

// A request the config turned off is skipped entirely, which has to hold even
// when the wire it would have built cannot be rendered. `disabled` guarding a
// body that reads a value nobody chose is the ordinary shape of this, and
// reporting an error there fails a whole submit chain over a request that was
// never going to run.
func TestADisabledRequestIsSkippedEvenWhenItsWireWouldNotBuild(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{}))

	res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
disabled = "{{ !resize }}"

[constants]
resize = false
[input]
disk = {}

[send]
method = "PUT"
path = "/x"

[send.body]
size = "{{ disk.size }}"
`), nil, nil)

	if res.Outcome != OutcomeSkipped {
		t.Errorf("outcome: got %s, want %s (%q)", res.Outcome, OutcomeSkipped, res.Message)
	}
	if n := up.requests.Load(); n != 0 {
		t.Errorf("a disabled request was sent, upstream saw %d", n)
	}
}

// One bad output, and the good one before it must not survive.
func TestAFailedRequestContributesNoOutputs(t *testing.T) {
	for range 20 {
		up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{"a": 1}))

		res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
[send]
path = "/x"

[output]
good = "{{ response.a }}"
bad = "{{ response.missing.deep }}"
`), nil, nil)

		if res.Outcome != OutcomeError {
			t.Fatalf("outcome: got %s, want %s", res.Outcome, OutcomeError)
		}
		if len(res.Outputs) != 0 {
			t.Fatalf("a failed request contributed %v", res.Outputs)
		}
	}
}

// An input that cannot resolve must not defeat `disabled`. A required env var
// nobody set is the ordinary shape: the request is turned off, so whether its
// environment is complete was never going to matter.
func TestADisabledRequestIsSkippedWhenAnInputCannotResolve(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{}))

	res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
disabled = "{{ true }}"

[input]
token = { env = "KLYFT_TEST_DEFINITELY_NOT_SET", required = true }

[send]
path = "/thing"
`), nil, nil)

	if res.Outcome != OutcomeSkipped || res.Message != "This request was disabled for this run." {
		t.Errorf("expected a disabled request, got %s (%q)", res.Outcome, res.Message)
	}
	if n := up.requests.Load(); n != 0 {
		t.Errorf("upstream saw %d calls", n)
	}
}

// A missing input cannot change a disabled condition that only reads constants.
func TestDisabledFromConstantsWithMissingInput(t *testing.T) {
	for _, disabled := range []string{"off", "global.paused", "off && global.paused"} {
		t.Run(disabled, func(t *testing.T) {
			up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{}))
			exec := newExecutor(t, up.URL, nil)
			exec.Submitting = true
			exec.global.Constants = map[string]any{"paused": true}
			first := decodeRequest(t, `
disabled = "{{ `+disabled+` }}"
[constants]
off = true
[input]
token = { env = "KLYFT_TEST_NOT_SET_EVER", required = true }
[send]
path = "/first"
[meta]
title = "Paused: {{ off }}"
`)
			caller := eval.Scope{"off": false, "global": map[string]any{"paused": false}}
			res := exec.Do(t.Context(), first, nil, caller)
			if res.Outcome != OutcomeSkipped || res.Title != "Paused: true" {
				t.Fatalf("expected a skipped request with its own title, got %s %q (%s)", res.Outcome, res.Title, res.Message)
			}
			next := decodeRequest(t, "[send]\npath='/second'")
			if res = exec.Do(t.Context(), next, nil, caller); res.Outcome != OutcomeOK || up.requests.Load() != 1 {
				t.Fatalf("expected only the second request, got %s with %d calls", res.Outcome, up.requests.Load())
			}
		})
	}
}

// A caller with its own `off = true` must not turn a failed input into a skip.
func TestADisabledFallbackDoesNotReadTheCallersScope(t *testing.T) {
	req := `
disabled = "{{ off }}"

[constants]
off = false
[input]
token = { env = "KLYFT_TEST_NOT_SET_EVER", required = true }

[send]
method = "POST"
path = "/first"
`
	for _, caller := range []eval.Scope{{"off": true}, {"off": false}} {
		up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{}))

		res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, req), nil, caller)

		// The request pins off to false, so it is never disabled whatever the
		// caller calls its own value.
		if res.Outcome != OutcomeError {
			t.Errorf("caller off=%v: outcome %s (%q), want %s",
				caller["off"], res.Outcome, res.Message, OutcomeError)
		}
	}
}

// The same request, reached as a poll target rather than run directly.
func TestAPollTargetsOutputsReadItsOwnInputs(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{"status": "stopped"}))

	status := decodeRequest(t, `
[input]
task = { required = true }

[send]
path = "/tasks/{{ task }}"

[output]
state = "{{ response.status }}"
which = "{{ task }}"
`)
	e := newExecutor(t, up.URL, map[string]*config.Request{"task-status": status})

	res := e.Do(t.Context(), decodeRequest(t, `
[send]
method = "POST"
path = "/go"

[poll]
use = "task-status"
interval = "1ms"
until = "{{ poll.state == 'stopped' }}"
success = "{{ false }}"
error = "task [{{ poll.which }}]"

[poll.input]
task = "{{ 'Task:1234' }}"
`), nil, nil)

	if !strings.Contains(res.Message, "Task:1234") {
		t.Errorf("an output reading the poll target's own input was empty: %q", res.Message)
	}
}

// An unknown name evaluates to nil rather than refusing, so a condition written
// in the negative comes back true against an empty scope. Answering `disabled`
// that way once the inputs have failed hides the failure behind a skip, and a
// submit chain continues past a skip.
func TestADisabledConditionThatReadsAnInputCannotAnswerWithoutOne(t *testing.T) {
	for _, tc := range []struct {
		name, disabled string
		want           Outcome
	}{
		{"reads an input", `{{ mode != 'live' }}`, OutcomeError},
		{"reads nothing", `{{ true }}`, OutcomeSkipped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{}))

			res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t,
				"disabled = \""+tc.disabled+"\"\n\n[input]\nmode = { default = \"live\" }\n"+
					"token = { env = \"KLYFT_TEST_NOT_SET_EVER\", required = true }\n\n"+
					"[send]\nmethod = \"POST\"\npath = \"/create\"\n"), nil, nil)

			if res.Outcome != tc.want {
				t.Errorf("outcome %s (%q), want %s", res.Outcome, res.Message, tc.want)
			}
		})
	}
}

// A required input with an unset env and a default resolves; without the
// default it ends the run.
func TestARequiredInputFallsBackToItsDefaultWhenTheVariableIsUnset(t *testing.T) {
	up := newUpstream(t, jsonHandler(http.StatusOK, map[string]any{}))

	res := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
[input]
mode = { required = true, env = "KLYFT_TEST_NOT_SET_EVER", default = "fallback" }

[send]
path = "/x/{{ mode }}"
`), nil, nil)

	if res.Outcome != OutcomeOK {
		t.Fatalf("outcome: got %s (%q), want %s", res.Outcome, res.Message, OutcomeOK)
	}
	if n := up.requests.Load(); n != 1 {
		t.Errorf("upstream saw %d calls, want 1", n)
	}
}

// An API that answers a failure with a useless message and the real reason
// somewhere else makes klyft report the useless one, because klyft has to
// guess which key means something. A config that declares `error` does not.
func TestAFailureMessageCanBeDeclared(t *testing.T) {
	const body = `{"message":"ok","errors":["disk full","quota exceeded"]}`
	up := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		//nolint:errcheck // nothing consumes a failed write in a test handler
		w.Write([]byte(body))
	})

	guessed := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
[send]
path = "/x"
`), nil, nil)
	if !strings.Contains(guessed.Message, "ok") {
		t.Fatalf("expected the guess to pick the useless key, got %q", guessed.Message)
	}

	declared := newExecutor(t, up.URL, nil).Do(t.Context(), decodeRequest(t, `
[send]
path = "/x"
[response]
error = "{{ join(response.errors, '; ') }}"
`), nil, nil)
	if !strings.Contains(declared.Message, "disk full; quota exceeded") {
		t.Errorf("declared error: got %q, want the real reason", declared.Message)
	}
}

// klyft scrubs every credential out of what it records, and the warning it
// emits when a config expression fails is something it records.
//
// expr-lang puts the offending value into its error text, so an upstream that
// echoes a credential back and a config that coerces that field put the
// credential in the error. The message beside it is scrubbed; the warning was
// not, which is a rule written twice with one copy missing.
func TestAFailedExpressionDoesNotLogTheCredential(t *testing.T) {
	const token = "MixedCaseSecret42"

	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		// The shape that matters: the upstream hands the credential back.
		writeJSON(w, http.StatusInternalServerError,
			map[string]any{"seen": r.Header.Get("X-Api-Token")})
	})

	global := decodeGlobal(t, "[api]\nbase_url = \""+up.URL+"\"\n\n"+`
[[credential]]
name = "token"
input = true
attach = "header"
header = "X-Api-Token"
value = "{{ credential.token }}"
`)
	e := NewExecutor(global, eval.NewCache(), map[string]string{"token": token}, nil)
	e.sleep = func(context.Context, time.Duration) error { return nil }

	var logged []string
	e.Warn = func(msg string, args ...any) {
		logged = append(logged, fmt.Sprint(append([]any{msg}, args...)...))
	}

	// int() of a string fails, and expr names the value it could not convert.
	res := e.Do(t.Context(), decodeRequest(t,
		"[send]\npath = \"/echo\"\n[response]\nerror = \"{{ int(response.seen) }}\"\n"), nil, nil)

	if !strings.Contains(res.Message, "[redacted]") {
		t.Errorf("the message was not scrubbed, got %q", res.Message)
	}
	for _, line := range logged {
		if strings.Contains(line, token) {
			t.Errorf("the credential reached the log:\n%s", line)
		}
	}
	if len(logged) == 0 {
		t.Fatal("nothing was warned, so this pins nothing")
	}
}

func TestInlinePollKeepsOriginalAndFinalResponses(t *testing.T) {
	up := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			writeJSON(w, http.StatusAccepted, map[string]string{"task": "ab"})
		case "/jobs/ab":
			writeJSON(w, http.StatusOK, map[string]string{"result": "ready"})
		default:
			http.NotFound(w, r)
		}
	})
	req := decodeRequest(t, `
[input]
z = {default = "jobs"}
a = {default = "{{ z }}"}
[send]
path="/start"
[response]
success="{{ http_status == 202 }}"
[poll]
until="{{ poll.http_status == 200 }}"
timeout="1s"
[poll.send]
path="/{{ a }}/{{ response.task }}"
[output]
summary="{{ response.task }}/{{ poll.response.result }}"
[meta]
Result="{{ poll.response.result }}"
`)
	res := newExecutor(t, up.URL, nil).Do(t.Context(), req, nil, nil)
	if res.Outcome != OutcomeOK || res.Outputs["summary"] != "ab/ready" || len(res.Details) != 1 || res.Details[0].Value != "ready" {
		t.Fatalf("got %+v", res)
	}
}
