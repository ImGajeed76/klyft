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
	"slices"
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
	mux         *http.ServeMux

	// metricReads turns the fixed request series a little on every read, so a
	// view refreshing on a tick shows a chart that moves.
	metricReads int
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

// What a plan grants. The limits are here rather than implied, because a
// proportion needs both numbers and klyft will not invent the second one.
const (
	deploymentLimit = 10
	memoryLimitMB   = 512
)

// Twenty-four hourly readings per project, written out rather than generated,
// so the docs can quote what a reader will actually see. The shapes differ on
// purpose: Atlas has a clear daily curve, Beacon is flat with one spike, and
// Corvus is nearly idle, which is what a sparkline has to stay readable across.
var requestSeries = map[string][]int{
	"atlas": {
		412, 388, 301, 254, 233, 251, 318, 502, 861, 1104, 1298, 1361,
		1422, 1388, 1301, 1247, 1195, 1102, 964, 831, 702, 615, 528, 466,
	},
	"beacon": {
		96, 94, 98, 91, 95, 99, 93, 97, 92, 96, 101, 98,
		94, 97, 512, 103, 95, 99, 92, 96, 94, 98, 95, 97,
	},
	"corvus": {
		3, 2, 4, 1, 0, 2, 3, 1, 2, 4, 3, 2,
		1, 3, 2, 0, 1, 2, 3, 2, 1, 4, 2, 3,
	},
}

// Memory against the plan's per-service limit, so a bar's rows share one scale.
// Atlas's worker is over it, which is the case klyft has to draw honestly
// rather than clamping the number along with the bar.
var serviceUsage = map[string][]map[string]any{
	"atlas": {
		{"service": "web", "memory_mb": 348, "requests": 18402},
		{"service": "api", "memory_mb": 461, "requests": 14118},
		{"service": "worker", "memory_mb": 549, "requests": 2044},
		{"service": "docs", "memory_mb": 96, "requests": 806},
	},
	"beacon": {
		{"service": "web", "memory_mb": 212, "requests": 2210},
		{"service": "api", "memory_mb": 188, "requests": 1904},
		{"service": "worker", "memory_mb": 240, "requests": 122},
		{"service": "cron", "memory_mb": 64, "requests": 18},
	},
	"corvus": {},
}

func newFake(slow time.Duration) *fake {
	f := &fake{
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
	f.mux = f.routes()
	return f
}

// routes wires the API. A ServeMux with method patterns rather than a switch
// over path suffixes, so a GET cannot reach a handler that mutates: klyft
// decides what is safe to run on page load from the method, and an upstream
// that ignored it would make that impossible to exercise honestly.
func (f *fake) routes() *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, _ *http.Request) {
		f.data(w, map[string]any{"version": "1.4.0"})
	})
	mux.HandleFunc("GET /v1/projects", func(w http.ResponseWriter, _ *http.Request) {
		f.data(w, projects)
	})
	mux.HandleFunc("GET /v1/projects/{project}/environments", func(w http.ResponseWriter, r *http.Request) {
		f.listEnvironments(w, r.PathValue("project"))
	})
	mux.HandleFunc("GET /v1/projects/{project}/metrics", func(w http.ResponseWriter, r *http.Request) {
		f.projectMetrics(w, r.PathValue("project"))
	})
	mux.HandleFunc("GET /v1/deployments", func(w http.ResponseWriter, r *http.Request) {
		f.listDeployments(w, r.URL.Query().Get("project"))
	})
	mux.HandleFunc("POST /v1/deployments", f.deploy)
	mux.HandleFunc("POST /v1/deployments/{id}/redeploy", func(w http.ResponseWriter, r *http.Request) {
		f.act(w, r.PathValue("id"), "building")
	})
	mux.HandleFunc("POST /v1/deployments/{id}/rollback", func(w http.ResponseWriter, r *http.Request) {
		f.act(w, r.PathValue("id"), "live")
	})
	mux.HandleFunc("POST /v1/projects/{project}/environments/{environment}/migrations",
		func(w http.ResponseWriter, _ *http.Request) {
			f.mu.Lock()
			id := f.startTaskLocked(3 * time.Second)
			f.mu.Unlock()
			f.data(w, map[string]any{"task": id})
		})
	mux.HandleFunc("GET /v1/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.taskState(w, r.PathValue("id"))
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		f.write(w, map[string]any{"message": "no such endpoint: " + r.Method + " " + r.URL.Path})
	})
	return mux
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.slow > 0 {
		time.Sleep(f.slow)
	}
	log.Printf("%s %s", r.Method, r.URL.Path)
	f.mux.ServeHTTP(w, r)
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

// projectMetrics answers what the example's charts read.
//
// Every number a widget draws is a field here, including the ones it measures
// against: klyft will not assume what a value is out of, so a plan that grants
// 512 MB per service and ten deployment slots has to say so. An API that only
// answered the used side would give klyft nothing to draw a proportion from,
// which is the shape of upstream this deliberately does not pretend away.
func (f *fake) projectMetrics(w http.ResponseWriter, project string) {
	if _, ok := environments[project]; !ok {
		w.WriteHeader(http.StatusNotFound)
		f.write(w, map[string]any{"message": "no such project: " + project})
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	// Rotated by how many times it has been asked, so a view on a refresh tick
	// visibly moves without the shape being different every time. Deterministic:
	// a test that asks once gets the series written below, in that order.
	//
	// Each reading carries how old it is, counted at answer time. The rotation
	// is a window sliding, so the oldest reading is always the leftmost one
	// whatever the values are. A client counting from the position instead is
	// right once and wrong on every later read.
	f.metricReads++
	series := rotate(requestSeries[project], f.metricReads-1)
	readings := make([]map[string]any, 0, len(series))
	for i, count := range series {
		readings = append(readings, map[string]any{
			"hours_ago": len(series) - i,
			"count":     count,
		})
	}

	used := 0
	for _, d := range f.deployments {
		if d.Project == project {
			used++
		}
	}

	f.data(w, map[string]any{
		"project": project,
		"window":  "requests per hour, last 24 hours",
		// One object per reading, which is what a metrics endpoint answers when
		// it wants a client to be able to label a point.
		"requests": readings,
		"services": serviceUsage[project],
		"plan": map[string]any{
			"deployments":       used,
			"deployment_limit":  deploymentLimit,
			"memory_limit_mb":   memoryLimitMB,
			"memory_limit_note": "per service",
		},
	})
}

// rotate turns a fixed series by n, so successive reads differ without the data
// being invented fresh each time.
func rotate(series []int, n int) []int {
	if len(series) == 0 {
		return nil
	}
	at := n % len(series)
	return append(append([]int{}, series[at:]...), series[:at]...)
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

	if i := slices.IndexFunc(f.deployments, func(d *deployment) bool { return d.ID == id }); i >= 0 {
		f.deployments[i].Status = status
		f.deployments[i].Deployed = "just now"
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
	// Copied out under the lock. Two tabs polling the same task otherwise race
	// the write below against each other's read.
	f.mu.Lock()
	t, ok := f.tasks[id]
	var state string
	var okFlag bool
	if ok {
		if time.Now().After(t.Done) {
			t.State = "finished"
		}
		state, okFlag = t.State, t.OK
	}
	f.mu.Unlock()

	if !ok {
		w.WriteHeader(http.StatusNotFound)
		f.write(w, map[string]any{"message": "no such task: " + id})
		return
	}
	f.data(w, map[string]any{"id": id, "state": state, "ok": okFlag})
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
