// Command klyft-fakeapi is a stand-in upstream for developing against.
//
// It answers a useful subset of the Proxmox VE API with invented data, so klyft
// can be exercised end to end without a cluster. Everything it returns is
// fabricated: no real node names, no real addresses, no real tokens.
//
// It exists so that developing klyft never requires pointing it at something
// that can actually create or destroy a machine.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"maps"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8006", "address to listen on")
	slow := flag.Duration("slow", 0, "delay every response, to see loading behaviour")
	flag.Parse()

	api := newFake(*slow)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           api,
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("fake upstream on http://%s/api2/json", *addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

// guest is one invented VM.
type guest struct {
	VMID   int    `json:"vmid"`
	Name   string `json:"name"`
	Node   string `json:"node"`
	Status string `json:"status"`
	Type   string `json:"type"`
	MaxMem int64  `json:"maxmem"`
	MaxCPU int    `json:"maxcpu"`
	Uptime int64  `json:"uptime"`
}

// task is an operation that outlives its response, so klyft's poll loop has
// something realistic to wait on.
type task struct {
	UPID       string
	Status     string
	ExitStatus string
	Done       time.Time
}

type fake struct {
	mu     sync.Mutex
	guests map[int]*guest
	tasks  map[string]*task
	nextID int
	slow   time.Duration
}

func newFake(slow time.Duration) *fake {
	f := &fake{
		guests: make(map[int]*guest),
		tasks:  make(map[string]*task),
		nextID: 146,
		slow:   slow,
	}

	for _, g := range []*guest{
		{VMID: 110, Name: "newt-panther", Node: "panther", Status: "running", MaxMem: 2 << 30, MaxCPU: 2, Uptime: 984213},
		{VMID: 130, Name: "docs-01", Node: "panther", Status: "running", MaxMem: 4 << 30, MaxCPU: 2, Uptime: 512004},
		{VMID: 142, Name: "web-01", Node: "panther", Status: "running", MaxMem: 2 << 30, MaxCPU: 2, Uptime: 88431},
		{VMID: 145, Name: "ci-runner", Node: "panther", Status: "stopped", MaxMem: 4 << 30, MaxCPU: 4},
		{VMID: 210, Name: "newt-badger", Node: "badger", Status: "running", MaxMem: 2 << 30, MaxCPU: 2, Uptime: 771002},
		{VMID: 220, Name: "backup-target", Node: "badger", Status: "paused", MaxMem: 8 << 30, MaxCPU: 2},
	} {
		g.Type = "qemu"
		f.guests[g.VMID] = g
	}
	return f
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.slow > 0 {
		time.Sleep(f.slow)
	}

	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	log.Printf("%s %s", r.Method, path)

	switch {
	case path == "/version":
		f.data(w, map[string]any{"version": "9.2.6", "release": "9.2"})

	case path == "/nodes":
		f.data(w, []any{
			map[string]any{"node": "panther", "status": "online", "maxcpu": 16, "maxmem": 64 << 30},
			map[string]any{"node": "badger", "status": "online", "maxcpu": 8, "maxmem": 40 << 30},
		})

	case path == "/cluster/resources":
		f.listGuests(w)

	// Deliberately awkward data for the showcase config: every badge word, a
	// name long enough to truncate, an empty string, and a number wide enough
	// to test a stat. A styling review is only worth anything against the
	// values that actually break a layout.
	case strings.HasPrefix(path, "/showcase/"):
		f.showcase(w, path)

	case path == "/cluster/nextid":
		f.mu.Lock()
		id := f.nextID
		f.mu.Unlock()
		f.data(w, strconv.Itoa(id))

	case strings.HasSuffix(path, "/qemu") && strings.HasPrefix(path, "/nodes/"):
		f.listTemplates(w, segment(path, 2))

	case strings.Contains(path, "/tasks/"):
		f.taskStatus(w, path)

	case strings.HasSuffix(path, "/clone"):
		f.clone(w, r, path)

	case strings.HasSuffix(path, "/status/start"):
		f.setStatus(w, path, "running")

	case strings.HasSuffix(path, "/status/stop"):
		f.setStatus(w, path, "stopped")

	case strings.HasSuffix(path, "/status/reboot"):
		f.setStatus(w, path, "running")

	default:
		w.WriteHeader(http.StatusNotFound)
		f.write(w, map[string]any{"message": "no such endpoint: " + path})
	}
}

// showcase serves the fixtures the showcase config renders.
func (f *fake) showcase(w http.ResponseWriter, path string) {
	if strings.HasSuffix(path, "/empty") {
		f.data(w, []any{})
		return
	}
	f.data(w, []any{
		map[string]any{"name": "web-01", "status": "running", "node": "panther", "size": 42, "owner": "ops"},
		map[string]any{"name": "db-primary-replica-eu-central-1a", "status": "stopped", "node": "badger", "size": 1048576, "owner": "platform"},
		map[string]any{"name": "ci", "status": "paused", "node": "panther", "size": 0, "owner": ""},
		map[string]any{"name": "backup", "status": "error", "node": "badger", "size": 7, "owner": "ops"},
		map[string]any{"name": "staging", "status": "unknown", "node": "panther", "size": 128, "owner": "team-with-a-very-long-name"},
	})
}

func (f *fake) listGuests(w http.ResponseWriter) {
	f.mu.Lock()
	defer f.mu.Unlock()

	ids := slices.Sorted(maps.Keys(f.guests))
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		g := f.guests[id]
		out = append(out, map[string]any{
			"vmid": g.VMID, "name": g.Name, "node": g.Node,
			"status": g.Status, "type": g.Type,
			"maxmem": g.MaxMem, "maxcpu": g.MaxCPU, "uptime": g.Uptime,
		})
	}
	f.data(w, out)
}

func (f *fake) listTemplates(w http.ResponseWriter, node string) {
	// Templates exist twice because the invented cluster has no shared storage,
	// which is the constraint that makes klyft's per-node template list matter.
	base := 9000
	if node == "badger" {
		base = 9100
	}
	f.data(w, []any{
		map[string]any{"vmid": base + 1, "name": "debian-13-trixie", "template": 1},
		map[string]any{"vmid": base + 2, "name": "ubuntu-26.04-lts", "template": 1},
		map[string]any{"vmid": base + 3, "name": "fedora-44", "template": 1},
		map[string]any{"vmid": 142, "name": "web-01", "template": 0},
	})
}

// clone starts a long operation and answers with a task id, the way a real
// upstream does. That is what gives klyft's poll loop something to wait on.
func (f *fake) clone(w http.ResponseWriter, r *http.Request, path string) {
	node := segment(path, 2)

	var body map[string]any
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			log.Printf("clone: unreadable body: %v", err)
		}
	}

	newid := 0
	if v, ok := body["newid"]; ok {
		newid = toInt(v)
	}
	name, ok := body["name"].(string)
	if !ok || name == "" {
		name = "clone-" + strconv.Itoa(newid)
	}

	f.mu.Lock()
	upid := fmt.Sprintf("UPID:%s:%08X:clone:%d", node, rand.Uint32(), newid)
	// Finishes a few seconds out, so a poll loop actually polls.
	f.tasks[upid] = &task{UPID: upid, Status: "running", ExitStatus: "OK", Done: time.Now().Add(4 * time.Second)}
	f.guests[newid] = &guest{VMID: newid, Name: name, Node: node, Status: "stopped", Type: "qemu", MaxMem: 2 << 30, MaxCPU: 2}
	if newid >= f.nextID {
		f.nextID = newid + 1
	}
	f.mu.Unlock()

	f.data(w, upid)
}

func (f *fake) setStatus(w http.ResponseWriter, path, status string) {
	node := segment(path, 2)
	vmid := toInt(segment(path, 4))

	f.mu.Lock()
	if g, ok := f.guests[vmid]; ok {
		g.Status = status
	}
	upid := fmt.Sprintf("UPID:%s:%08X:%s:%d", node, rand.Uint32(), status, vmid)
	f.tasks[upid] = &task{UPID: upid, Status: "running", ExitStatus: "OK", Done: time.Now().Add(2 * time.Second)}
	f.mu.Unlock()

	f.data(w, upid)
}

func (f *fake) taskStatus(w http.ResponseWriter, path string) {
	upid := segment(path, 4)

	f.mu.Lock()
	t, ok := f.tasks[upid]
	if ok && time.Now().After(t.Done) {
		t.Status = "stopped"
	}
	f.mu.Unlock()

	if !ok {
		w.WriteHeader(http.StatusNotFound)
		f.write(w, map[string]any{"message": "no such task"})
		return
	}
	f.data(w, map[string]any{
		"upid": t.UPID, "status": t.Status, "exitstatus": t.ExitStatus,
	})
}

// data wraps a payload the way the real API does, under a "data" key.
func (f *fake) data(w http.ResponseWriter, payload any) {
	f.write(w, map[string]any{"data": payload})
}

func (f *fake) write(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("writing response: %v", err)
	}
}

// segment returns the nth slash-separated part of a path, counting the leading
// empty one, or "" when there are too few.
func segment(path string, n int) string {
	parts := strings.Split(path, "/")
	if n < len(parts) {
		return parts[n]
	}
	return ""
}

func toInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		n, err := strconv.Atoi(x)
		if err != nil {
			return 0
		}
		return n
	default:
		return 0
	}
}
