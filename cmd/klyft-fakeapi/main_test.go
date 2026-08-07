package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// The fake upstream is the only Go in this repo that had no test at all, so the
// -race pass in `make check` never looked at it. It is concurrent by nature: a
// browser polls a task from every open tab while a submit is appending to the
// same slice.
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
		closeBody(t, res)
	}
}

// closeBody keeps the linter's error check in one place rather than at every
// call site in this file.
func closeBody(t *testing.T, res *http.Response) {
	t.Helper()
	if err := res.Body.Close(); err != nil {
		t.Error(err)
	}
}

func postTask(t *testing.T, url, body string) string {
	t.Helper()
	res, err := http.Post(url, "application/json", strings.NewReader(body)) //nolint:noctx // as above
	if err != nil {
		t.Fatal(err)
	}
	defer closeBody(t, res)

	var decoded struct {
		Data struct{ Task string } `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&decoded); err != nil {
		t.Fatalf("decoding %s: %v", url, err)
	}
	return decoded.Data.Task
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
		closeBody(t, res)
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

	res, err := http.Get(srv.URL + "/v1/tasks/" + id) //nolint:noctx // a local test server
	if err != nil {
		t.Fatal(err)
	}
	defer closeBody(t, res)

	var decoded struct {
		Data struct{ State string } `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Data.State != "finished" {
		t.Errorf("state: got %q, want finished", decoded.Data.State)
	}
}
