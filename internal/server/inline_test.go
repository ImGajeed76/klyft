package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func startDashboardAction(t *testing.T, s *Server) string {
	t.Helper()
	body := get(t, s, "/views/dash", unlocked()).Body.String()
	_, tail, ok := strings.Cut(body, `"_inline":"`)
	if !ok {
		t.Fatal("no inline action on dashboard")
	}
	token, _, _ := strings.Cut(tail, `"`)
	w := post(t, s, "/inline/dash/action-1", url.Values{"_inline": {token}}, unlocked())
	var started struct{ ID string }
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &started) != nil || started.ID == "" {
		t.Fatalf("starting action: %d %s", w.Code, w.Body.String())
	}
	return started.ID
}

func TestInlineActionPreservesCapturedNumbers(t *testing.T) {
	for _, tc := range []struct{ expr, want string }{
		{"index % 2", "/item/0"},
		{"large", "/item/9007199254740993"},
		{"row.count % 2", "/item/1"},
		{"type(row.metrics[0])", "/item/float"},
		{"toJSON(row.tags)", "/item/[]"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			up := newUpstream(t)
			files := fixture()
			files["views/dash.toml"] = `
[constants]
large=9007199254740993
[[widget]]
type="table"
source=[{count=3,metrics=[2.0],tags=[]}]
  [[widget.column]]
  type="button"
  label="Go"
  [widget.column.send]
  path="/item/{{ ` + tc.expr + ` }}"
`
			s := newServer(t, up, files)
			awaitRun(t, s, startDashboardAction(t, s))
			if calls := up.calls(); !slices.Equal(calls, []string{tc.want}) {
				t.Fatalf("calls %v, want %s", calls, tc.want)
			}
		})
	}
}

func TestInlineActionCaptureLimit(t *testing.T) {
	const prefix = `
[constants]
items=[{id="a",description="`
	const suffix = `"}]
[[widget]]
type="table"
source="{{ items }}"
  [[widget.column]]
  type="button"
  label="Go"
  [widget.column.send]
  path="/item/{{ row.id }}"
`
	view := prefix + strings.Repeat("x", 800*1024) + suffix

	t.Run("simple lookup", func(t *testing.T) {
		up := newUpstream(t)
		files := fixture()
		files["views/dash.toml"] = view
		s := newServer(t, up, files)
		awaitRun(t, s, startDashboardAction(t, s))
		if calls := up.calls(); !slices.Equal(calls, []string{"/item/a"}) {
			t.Fatalf("unexpected calls %v", calls)
		}
	})
	t.Run("whole row", func(t *testing.T) {
		files := fixture()
		files["views/dash.toml"] = view + `
  [widget.column.send.body]
  item="{{ row }}"
  [[widget.column]]
  type="actions"
  display="menu"
    [[widget.column.action]]
    label="Send"
    [widget.column.action.send]
    path="/other"
    [widget.column.action.send.body]
    item="{{ row }}"
[[widget]]
type="button"
label="Send all"
confirm="Send all?"
[widget.send]
path="/all"
[widget.send.body]
all="{{ items }}"
`
		s := newServer(t, newUpstream(t), files)
		body := get(t, s, "/views/dash", unlocked()).Body.String()
		if strings.Contains(body, `hx-post="/inline/`) || strings.Contains(body, `"_inline"`) ||
			strings.Count(body, "disabled") < 3 || strings.Count(body, "Action data exceeds the 1 MiB limit.") != 3 {
			t.Error("expected unavailable row, menu and widget actions with a size explanation and no POST")
		}
	})
}

func TestInlineActionMergesFieldReads(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"{{ row.id }}/{{ row['detail'].code }}", "/item/a/b"},
		{"{{ row.id }}/{{ row[field] }}", "/item/a/other"},
		{"{{ len(row) }}/{{ row.id }}", "/item/3/a"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			up := newUpstream(t)
			files := fixture()
			files["views/dash.toml"] = `
[constants]
field="name"
[[widget]]
type="table"
source=[{id="a",detail={code="b"},name="other"}]
  [[widget.column]]
  type="button"
  label="Go"
  [widget.column.send]
  path="/item/` + tc.path + `"
  [widget.column.send.header]
  X-Item="{{ row.id }}"
`
			s := newServer(t, up, files)
			awaitRun(t, s, startDashboardAction(t, s))
			if calls := up.calls(); !slices.Equal(calls, []string{tc.want}) {
				t.Fatalf("calls %v, want %s", calls, tc.want)
			}
		})
	}
}

func TestInlineActionPreservesGroupedValues(t *testing.T) {
	for _, tc := range []struct{ group, lookup, want string }{
		{"groupBy(1..4, # % 2)", "len(groups[0])", "/preview/2"},
		{
			"groupBy([{key: 1, id: 'expr'}, {key: one, id: 'toml'}, {key: '1', id: 'text'}], #.key)",
			"groups[1][0].id + '-' + groups[one][0].id + '-' + groups['1'][0].id",
			"/preview/expr-toml-text",
		},
	} {
		t.Run(tc.lookup, func(t *testing.T) {
			up := newUpstream(t)
			files := fixture()
			files["views/dash.toml"] = `
[constants]
one=1
[[compute]]
groups="{{ ` + tc.group + ` }}"
[[widget]]
type="button"
label="Preview"
[widget.send]
path="/preview/{{ ` + tc.lookup + ` }}"
`
			s := newServer(t, up, files)
			awaitRun(t, s, startDashboardAction(t, s))
			if calls := up.calls(); !slices.Equal(calls, []string{tc.want}) {
				t.Fatalf("calls %v, want %s", calls, tc.want)
			}
		})
	}
}

func TestInlineActionPollRetainsConfigAcrossReload(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	poll := make(chan string, 1)
	up := &upstream{Server: httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			close(started)
			<-release
		} else {
			poll <- r.URL.Path
		}
		w.WriteHeader(http.StatusNoContent)
	}))}
	t.Cleanup(up.Close)
	files := fixture()
	files["views/dash.toml"] = `
[[widget]]
type="button"
label="Start"
[widget.send]
path="/start"
[widget.poll]
use="read"
interval="1ms"
until="{{ true }}"
`
	s := newServer(t, up, files)
	id := startDashboardAction(t, s)
	func() {
		defer close(release)
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("initial call did not start")
		}
		path := filepath.Join(s.root, "requests", "read.toml")
		if err := os.WriteFile(path, []byte("[send]\npath='/new'"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.Reload(); err != nil {
			t.Fatal(err)
		}
	}()
	awaitRun(t, s, id)
	select {
	case path := <-poll:
		if path != "/items" {
			t.Fatalf("poll used %q, want original /items", path)
		}
	default:
		t.Fatal("missing poll")
	}
}
