// Command klyft-fakeapi is a stand-in upstream for developing against.
//
// It serves Skiff, an invented deployment service: projects contain
// environments, and a deployment puts a version of a service into one. Nothing
// it returns exists. There is no Skiff to point klyft at, which is the point,
// since developing klyft should never require something that can really deploy.
//
// It is matched to examples/skiff and to the docs, so a reader can run both and
// see exactly what is written down.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8500", "address to listen on")
	slow := flag.Duration("slow", 0, "delay every response, to see loading behaviour")
	flag.Parse()

	api := newFake(*slow)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           api,
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("fake Skiff upstream on http://%s/v1", *addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

// deployment is one version of one service running in one environment.
//
// Deployed is a preformatted string rather than a timestamp, because klyft
// ships no date vocabulary and would render a number. Plenty of real APIs
// answer this way for the same reason.
type deployment struct {
	ID          string `json:"id"`
	Service     string `json:"service"`
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Version     string `json:"version"`
	Status      string `json:"status"`
	Deployed    string `json:"deployed"`
}

// task is an operation that outlives its response, so klyft's poll loop has
// something to wait on.
type task struct {
	ID    string
	State string
	OK    bool
	Done  time.Time
}

type fake struct {
	mu          sync.Mutex
	deployments []*deployment
	tasks       map[string]*task
	slow        time.Duration
}

// Environments differ per project on purpose. That is what makes the deploy
// flow's second dropdown depend on its first: picking a project has to change
// what the next step can offer, or the dependency is invisible.
var environments = map[string][]string{
	"atlas":  {"production", "staging", "preview"},
	"beacon": {"production", "staging"},
	"corvus": {"staging"},
}

var projects = []map[string]any{
	{"id": "atlas", "name": "Atlas"},
	{"id": "beacon", "name": "Beacon"},
	{"id": "corvus", "name": "Corvus"},
}

func newFake(slow time.Duration) *fake {
	return &fake{
		tasks: make(map[string]*task),
		slow:  slow,
		// Every status appears, so a badge column has all four colours to draw
		// and a stat has something to count. Corvus has nothing, which is what
		// the empty state reads.
		deployments: []*deployment{
			{ID: "dep_8f21", Service: "web", Project: "atlas", Environment: "production", Version: "a3f9c21", Status: "live", Deployed: "2 hours ago"},
			{ID: "dep_8f22", Service: "api", Project: "atlas", Environment: "production", Version: "a3f9c21", Status: "live", Deployed: "2 hours ago"},
			{ID: "dep_8f23", Service: "worker", Project: "atlas", Environment: "production", Version: "7d41e08", Status: "failed", Deployed: "20 minutes ago"},
			{ID: "dep_8f24", Service: "web", Project: "atlas", Environment: "staging", Version: "c05b7ea", Status: "building", Deployed: "just now"},
			{ID: "dep_8f25", Service: "docs", Project: "atlas", Environment: "preview", Version: "1e6a4d3", Status: "stopped", Deployed: "6 days ago"},
			{ID: "dep_8f26", Service: "api", Project: "atlas", Environment: "staging", Version: "c05b7ea", Status: "live", Deployed: "an hour ago"},
			{ID: "dep_8f27", Service: "worker", Project: "atlas", Environment: "staging", Version: "c05b7ea", Status: "live", Deployed: "an hour ago"},
			{ID: "dep_8f28", Service: "docs", Project: "atlas", Environment: "staging", Version: "c05b7ea", Status: "failed", Deployed: "40 minutes ago"},
			{ID: "dep_8f29", Service: "web", Project: "beacon", Environment: "production", Version: "b82f550", Status: "live", Deployed: "3 days ago"},
			{ID: "dep_8f2a", Service: "api", Project: "beacon", Environment: "production", Version: "b82f550", Status: "live", Deployed: "3 days ago"},
			{ID: "dep_8f2b", Service: "worker", Project: "beacon", Environment: "production", Version: "b82f550", Status: "stopped", Deployed: "3 days ago"},
			{ID: "dep_8f2c", Service: "cron", Project: "beacon", Environment: "staging", Version: "4ac9910", Status: "live", Deployed: "yesterday"},
			{ID: "dep_8f2d", Service: "docs", Project: "beacon", Environment: "staging", Version: "4ac9910", Status: "building", Deployed: "just now"},
		},
	}
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.slow > 0 {
		time.Sleep(f.slow)
	}

	path := strings.TrimPrefix(r.URL.Path, "/v1")
	log.Printf("%s %s", r.Method, path)

	switch {
	case path == "/version":
		f.data(w, map[string]any{"version": "1.4.0"})

	case path == "/projects":
		f.data(w, projects)

	case strings.HasPrefix(path, "/projects/") && strings.HasSuffix(path, "/environments"):
		f.listEnvironments(w, resourceID(path))

	case path == "/deployments" && r.Method == http.MethodGet:
		f.listDeployments(w, r.URL.Query().Get("project"))

	case path == "/deployments" && r.Method == http.MethodPost:
		f.deploy(w, r)

	case strings.HasSuffix(path, "/redeploy"):
		f.act(w, resourceID(path), "building")

	case strings.HasSuffix(path, "/rollback"):
		f.act(w, resourceID(path), "live")

	case strings.HasSuffix(path, "/migrations"):
		f.mu.Lock()
		task := f.startTaskLocked(3 * time.Second)
		f.mu.Unlock()
		f.data(w, map[string]any{"task": task})

	case strings.HasPrefix(path, "/tasks/"):
		f.taskState(w, resourceID(path))

	default:
		w.WriteHeader(http.StatusNotFound)
		f.write(w, map[string]any{"message": "no such endpoint: " + path})
	}
}

func (f *fake) listEnvironments(w http.ResponseWriter, project string) {
	names, ok := environments[project]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		f.write(w, map[string]any{"message": "no such project: " + project})
		return
	}

	out := make([]any, 0, len(names))
	for _, name := range names {
		out = append(out, map[string]any{"id": name, "name": title(name)})
	}
	f.data(w, out)
}

// listDeployments answers the whole list, or one project's. A project with
// nothing deployed answers an empty list rather than a 404, which is what lets
// the example show an empty state without an error.
func (f *fake) listDeployments(w http.ResponseWriter, project string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]any, 0, len(f.deployments))
	for _, d := range f.deployments {
		if project != "" && d.Project != project {
			continue
		}
		out = append(out, d)
	}
	f.data(w, out)
}

// deploy starts a long operation and answers with a task id, the way a real
// upstream does. That is what gives klyft's poll loop something to wait on.
func (f *fake) deploy(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			log.Printf("deploy: unreadable body: %v", err)
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.deployments = append(f.deployments, &deployment{
		ID:          fmt.Sprintf("dep_%04x", rand.Uint32()&0xffff),
		Service:     str(body, "service"),
		Project:     str(body, "project"),
		Environment: str(body, "environment"),
		Version:     str(body, "version"),
		Status:      "building",
		Deployed:    "just now",
	})
	f.data(w, map[string]any{"task": f.startTaskLocked(4 * time.Second)})
}

// act redeploys or rolls back, moving the deployment to a new status.
func (f *fake) act(w http.ResponseWriter, id, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, d := range f.deployments {
		if d.ID == id {
			d.Status = status
			d.Deployed = "just now"
		}
	}
	f.data(w, map[string]any{"task": f.startTaskLocked(3 * time.Second)})
}

// startTaskLocked registers an operation that finishes a few seconds out, so a
// poll loop actually polls rather than completing on its first look.
func (f *fake) startTaskLocked(after time.Duration) string {
	id := fmt.Sprintf("tsk_%08x", rand.Uint32())
	f.tasks[id] = &task{ID: id, State: "running", OK: true, Done: time.Now().Add(after)}
	return id
}

func (f *fake) taskState(w http.ResponseWriter, id string) {
	f.mu.Lock()
	t, ok := f.tasks[id]
	if ok && time.Now().After(t.Done) {
		t.State = "finished"
	}
	f.mu.Unlock()

	if !ok {
		w.WriteHeader(http.StatusNotFound)
		f.write(w, map[string]any{"message": "no such task: " + id})
		return
	}
	f.data(w, map[string]any{"id": t.ID, "state": t.State, "ok": t.OK})
}

// data wraps a payload under a "data" key, the way plenty of real APIs do. It
// is what gives the examples a `response.data` to reach into.
func (f *fake) data(w http.ResponseWriter, payload any) {
	f.write(w, map[string]any{"data": payload})
}

func (f *fake) write(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("writing response: %v", err)
	}
}

// resourceID returns the id in a /<collection>/<id>/... path, or "".
func resourceID(path string) string {
	parts := strings.Split(path, "/")
	if len(parts) > 2 {
		return parts[2]
	}
	return ""
}

// str reads a string out of a decoded JSON body, or "" if it is absent or is
// something else.
func str(body map[string]any, key string) string {
	if s, ok := body[key].(string); ok {
		return s
	}
	return ""
}

func title(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
