package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// The fake upstream is concurrent by nature: a browser polls one task from
// every open tab while row buttons mutate the deployments beside it. Whether
// the mutex actually covers that is a question only -race answers.
func TestConcurrentPollingAndDeploying(t *testing.T) {
	f := newFake(0)
	srv := httptest.NewServer(f)
	defer srv.Close()

	// Start something to poll, so the state a poller mutates actually exists.
	task := postTask(t, srv.URL+"/v1/deployments",
		`{"project":"corvus","environment":"staging","service":"web","version":"a3f9c21"}`)

	// Already due, so every poller takes the branch that writes State. Left in
	// the future the write never happens and this test races nothing.
	f.mu.Lock()
	f.tasks[task].Done = time.Now().Add(-time.Second)
	f.mu.Unlock()

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(3)
		go func() { defer wg.Done(); hammer(t, srv.URL+"/v1/tasks/"+task) }()
		go func() { defer wg.Done(); hammer(t, srv.URL+"/v1/deployments") }()
		go func() {
			defer wg.Done()
			postTask(t, srv.URL+"/v1/deployments/dep_8f21/rollback", "")
		}()
	}
	wg.Wait()
}

func hammer(t *testing.T, url string) {
	t.Helper()
	for range 25 {
		res, err := http.Get(url) //nolint:noctx // a local test server, bounded by the loop
		if err != nil {
			t.Error(err)
			return
		}
		drain(res)
	}
}

// drain reads a response to the end and closes it.
//
// Reading it out is what lets net/http reuse the connection: without that,
// every request in the loop above opens a new one, and a test meant to run
// requests concurrently ends up measuring TCP setup instead.
func drain(res *http.Response) {
	//nolint:errcheck // the body is being discarded; a failure changes nothing
	io.Copy(io.Discard, res.Body)
	//nolint:errcheck // same
	res.Body.Close()
}

// decodeData reads the payload out of the fake's {"data": ...} envelope.
//
// t.Error rather than t.Fatal: this is called from goroutines, where Fatal only
// stops the one it is called on and leaves the WaitGroup waiting.
func decodeData[T any](t *testing.T, res *http.Response) T {
	t.Helper()
	defer drain(res)

	var decoded struct {
		Data T `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&decoded); err != nil {
		t.Error(err)
	}
	return decoded.Data
}

// postTask fires a write and returns the task id it answers with.
func postTask(t *testing.T, url, body string) string {
	t.Helper()
	//nolint:noctx,bodyclose // a local test server, and decodeData drains and closes
	res, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Error(err)
		return ""
	}
	return decodeData[struct{ Task string }](t, res).Task
}

// A write reachable by GET would make it impossible to exercise klyft's own
// rule that a view runs reads only.
func TestWritesNeedTheirMethod(t *testing.T) {
	srv := httptest.NewServer(newFake(0))
	defer srv.Close()

	for _, path := range []string{
		"/v1/deployments/dep_8f21/rollback",
		"/v1/deployments/dep_8f21/redeploy",
		"/v1/projects/atlas/environments/staging/migrations",
	} {
		res, err := http.Get(srv.URL + path) //nolint:noctx // a local test server
		if err != nil {
			t.Fatal(err)
		}
		drain(res)
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: got %d, want 404", path, res.StatusCode)
		}
	}
}

// A task reports finished once its deadline passes, which is what klyft's poll
// loop waits for.
func TestATaskFinishes(t *testing.T) {
	f := newFake(0)
	srv := httptest.NewServer(f)
	defer srv.Close()

	id := postTask(t, srv.URL+"/v1/deployments/dep_8f21/redeploy", "")

	f.mu.Lock()
	f.tasks[id].Done = time.Now().Add(-time.Second)
	f.mu.Unlock()

	//nolint:noctx,bodyclose // a local test server, and decodeData drains and closes
	res, err := http.Get(srv.URL + "/v1/tasks/" + id)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeData[struct{ State string }](t, res).State; got != "finished" {
		t.Errorf("state: got %q, want finished", got)
	}
}

// The metrics endpoint is what the example's charts read, so its shape is a
// contract with examples/skiff and with the docs. Both halves of every
// proportion are here: klyft will not draw a bar from the used side alone.
func TestMetricsAnswerBothHalvesOfEveryProportion(t *testing.T) {
	srv := httptest.NewServer(newFake(0))
	defer srv.Close()

	//nolint:noctx,bodyclose // a local test server, and decodeData drains and closes
	res, err := http.Get(srv.URL + "/v1/projects/atlas/metrics")
	if err != nil {
		t.Fatal(err)
	}
	got := decodeData[struct {
		Requests []struct {
			HoursAgo int `json:"hours_ago"`
			Count    int
		}
		Services []struct {
			Service  string
			MemoryMB int `json:"memory_mb"`
		}
		Plan struct {
			Deployments     int
			DeploymentLimit int `json:"deployment_limit"`
			MemoryLimitMB   int `json:"memory_limit_mb"`
		}
	}](t, res)

	// The first read is the series as written, so the docs can quote it.
	if len(got.Requests) != 24 || got.Requests[0].Count != 412 {
		t.Errorf("requests: got %d readings starting %d, want 24 starting 412",
			len(got.Requests), got.Requests[0].Count)
	}

	// Each reading says how old it is, counted at answer time. A client that
	// counted from the position instead would be right once: the window slides
	// on every read, and the oldest reading stays leftmost while the values
	// move under it.
	if got.Requests[0].HoursAgo != 24 || got.Requests[23].HoursAgo != 1 {
		t.Errorf("ages run %d..%d, want 24..1 whatever the values are",
			got.Requests[0].HoursAgo, got.Requests[23].HoursAgo)
	}
	if got.Plan.DeploymentLimit == 0 || got.Plan.MemoryLimitMB == 0 {
		t.Error("a plan with no limits gives a progress widget nothing to measure against")
	}
	if got.Plan.Deployments != 8 {
		t.Errorf("deployments in use: got %d, want the 8 atlas rows in the fixture", got.Plan.Deployments)
	}

	// One service deliberately exceeds the limit, because a bar that fills past
	// its scale is the case klyft has to draw honestly.
	over := false
	for _, s := range got.Services {
		if s.MemoryMB > got.Plan.MemoryLimitMB {
			over = true
		}
	}
	if !over {
		t.Error("no service is over its memory limit, so the overfull bar is never exercised")
	}
}

// A project with nothing in it answers empty lists rather than a 404, which is
// what lets the example show an authored empty state instead of an error.
func TestAnIdleProjectStillReportsMetrics(t *testing.T) {
	srv := httptest.NewServer(newFake(0))
	defer srv.Close()

	//nolint:noctx,bodyclose // a local test server, and decodeData drains and closes
	res, err := http.Get(srv.URL + "/v1/projects/corvus/metrics")
	if err != nil {
		t.Fatal(err)
	}
	got := decodeData[struct {
		Services []map[string]any
		Plan     struct{ Deployments int }
	}](t, res)

	if len(got.Services) != 0 || got.Plan.Deployments != 0 {
		t.Errorf("corvus reports %d services and %d deployments, want none",
			len(got.Services), got.Plan.Deployments)
	}
}
