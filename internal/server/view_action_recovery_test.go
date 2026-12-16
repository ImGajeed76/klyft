package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

const actionFilter = `
[[request]]
use="read"
[[element]]
name="target"
type="select"
options="{{ map(items, .id) }}"
url=true
`

func TestViewActionKeepsSelectedTarget(t *testing.T) {
	files := fixture()
	files["requests/write.toml"] = strings.Replace(files["requests/write.toml"], "required = true", `required = true, default = "a"`, 1)
	files["views/dash.toml"] = actionFilter + `
[[widget]]
type="button"
label="Apply"
request="write"
pass=["target"]
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	const (
		path     = "/views/dash"
		selected = path + "?target=b"
	)
	actionURL := func(body string) string {
		_, after, found := strings.Cut(body, `hx-post="/actions/`)
		if !found {
			return ""
		}
		suffix, _, _ := strings.Cut(after, `"`)
		return "/actions/" + suffix
	}
	if got := actionURL(get(t, s, selected, unlocked()).Body.String()); got != "/actions/write?target=b" {
		t.Fatalf("selected target: %q", got)
	}
	values := url.Values{"filter_target": {"b"}}
	fail.Store(true)
	w := post(t, s, path, values, unlocked())
	if got := actionURL(w.Body.String()); got != "" {
		awaitSubmit(t, s, post(t, s, got, nil, unlocked()))
		t.Fatalf("unverified selection offered %s and reached %v", got, up.calls())
	}
	if w.Header().Get("HX-Replace-Url") != selected || !strings.Contains(w.Body.String(), "Action data is unavailable.") {
		t.Fatal("expected the same bookmark and a disabled action with a reason")
	}
	recovered := actionURL(post(t, s, path, values, unlocked()).Body.String())
	if recovered != "/actions/write?target=b" {
		t.Fatalf("recovered target: %q", recovered)
	}
	awaitSubmit(t, s, post(t, s, recovered, nil, unlocked()))
	if got := up.calls(); !slices.Equal(got, []string{"/items", "/items", "/items", "/touch/b"}) {
		t.Fatalf("wrong target or unexpected request: %v", got)
	}
	values.Set("filter_target", "")
	if got := actionURL(post(t, s, path, values, unlocked()).Body.String()); got != "/actions/write" {
		t.Errorf("explicitly cleared input should still allow the default: %q", got)
	}
}

func TestViewActionDependencies(t *testing.T) {
	for _, tc := range []struct{ name, widget, route string }{
		{"inline", `
[[widget]]
type="button"
label="Apply"
[widget.send]
path="/go/{{ target ?? 'a' }}"`, "/inline/"},
		{"confirmation", `
[[widget]]
type="button"
label="Apply"
request="write"
input={target="fixed"}
confirm="Apply to {{ target ?? 'a' }}?"`, "/actions/write?target=fixed"},
		{"disabled", `
[[widget]]
type="button"
label="Apply"
request="write"
input={target="fixed"}
disabled="{{ target == 'a' }}"`, "/actions/write?target=fixed"},
		{"visibility", `
[[widget]]
type="button"
visible="{{ target != 'a' }}"
label="Apply"
request="write"
input={target="fixed"}`, "/actions/write?target=fixed"},
		{"row", `
[[widget]]
type="table"
source="{{ [target ?? 'a'] }}"
[[widget.column]]
type="button"
label="Apply"
request="write"
input={target="item-{{ row }}"}`, "/actions/write?target=item-"},
		{"index", `
[[widget]]
type="table"
source="{{ [target ?? 'a'] }}"
[[widget.column]]
type="button"
label="Apply"
request="write"
input={target="{{ index }}"}`, "/actions/write?target=0"},
		{"group", `
[[widget]]
type="table"
source=["fixed"]
[[widget.column]]
type="actions"
display="menu"
[[widget.column.action]]
label="Apply"
[widget.column.action.send]
path="/go/{{ target ?? 'a' }}/{{ row }}"`, "/inline/"},
		{"launch", `
[[widget]]
type="button"
label="Open"
klyft="flow"
pass=["target"]`, "/klyfts/flow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = "[input]\ntarget={}\n" + strings.TrimPrefix(files["klyfts/flow.toml"], "\ntitle = \"Flow\"\n")
			files["views/dash.toml"] = actionFilter + tc.widget + `
[[widget]]
type="button"
label="Independent"
request="write"
input={target="other"}
`
			up, fail, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/views/dash?target=b"
			fail.Store(true)
			body := get(t, s, path, unlocked()).Body.String()
			reason := strings.Contains(body, "Action data is unavailable.")
			if !reason || strings.Contains(body, `"_inline":"`) || strings.Contains(body, tc.route) {
				t.Error("an unavailable action should have a reason and no destination or payload")
			}
			if !strings.Contains(body, `hx-post="/actions/write?target=other"`) {
				t.Error("unrelated action blocked")
			}
			body = get(t, s, path, unlocked()).Body.String()
			if !strings.Contains(body, tc.route) || strings.Contains(body, "Action data is unavailable.") {
				t.Error("action did not recover")
			}
			want := 1
			if tc.name == "confirmation" {
				want++ // Both the opener and the action in the dialog.
			}
			if got := strings.Count(body, `data-action-filters="filter_target"`); got != want {
				t.Errorf("got %d filter-dependent actions, want %d", got, want)
			}
		})
	}
}

func TestActionFiltersFollowValues(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[element]]
type="text"
name="source"
default="a"
[[request]]
[request.send]
path="/items"
query.scope="{{ source }}"
[request.output]
rows="{{ response.data }}"
[[element]]
type="select"
name="target"
options="{{ map(rows, .id) }}"
default="a"
[[compute]]
chosen="{{ target }}"
[[widget]]
type="button"
label="Apply"
request="write"
input={target="{{ chosen }}"}
[[widget]]
type="button"
label="Direct"
request="write"
input={target="{{ source }}"}
[[widget]]
type="button"
label="Independent"
request="write"
input={target="other"}
`
	up, _, _ := selectionSource(t)
	body := get(t, newServer(t, up, files), "/views/dash", unlocked()).Body.String()
	if strings.Count(body, "data-action-filters=") != 2 ||
		!strings.Contains(body, `data-action-filters="filter_source filter_target"`) ||
		!strings.Contains(body, `data-action-filters="filter_source"`) {
		t.Fatal("expected only the direct and transitive filter dependencies on the two affected actions")
	}
}

func TestActionFiltersRespectSkippedWiring(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[element]]
type="toggle"
name="lookup"
[[element]]
type="text"
name="source"
[[compute]]
dest="fixed"
[[request]]
disabled="{{ !lookup }}"
[request.send]
path="/items"
query.scope="{{ source }}"
[request.output]
dest="{{ response.data[0].id }}"
[[widget]]
type="button"
label="Apply"
request="write"
input={target="{{ dest }}"}
`
	up, _, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	body := get(t, s, path, unlocked()).Body.String()
	if !strings.Contains(body, `data-action-filters="filter_lookup"`) {
		t.Error("a skipped lookup should depend only on its switch")
	}
	body = post(t, s, path, url.Values{"filter_lookup": {"true"}}, unlocked()).Body.String()
	if !strings.Contains(body, `data-action-filters="filter_lookup filter_source"`) {
		t.Error("an active lookup must track its input too")
	}
}
