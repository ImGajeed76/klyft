package server

import (
	"slices"
	"strings"
	"testing"
)

func TestActionInputFailure(t *testing.T) {
	files := fixture()
	files["requests/write.toml"] = strings.Replace(files["requests/write.toml"], "required = true", `required = true, default = "a"`, 1)
	files["klyfts/flow.toml"] = `
[input]
target={default="a"}
[[submit]]
use="write"
pass=["target"]
`
	files["views/dash.toml"] = `
[[request]]
use="read"
[[widget]]
type="table"
source="{{ [{name: 'Staging', ids: map(filter(items, .id == 'b'), .id)}, {name: 'Production', ids: ['a']}] }}"
row_name="{{ row.name }}"
[[widget.column]]
type="actions"
display="menu"
[[widget.column.action]]
label="Apply"
confirm="Apply to {{ row.name }}?"
request="write"
input={target="{{ row.ids[0] }}"}
[[widget.column.action]]
label="Open"
klyft="flow"
input={target="{{ row.ids[0] }}"}
`
	up, _, empty := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	empty.Store(true)
	body := get(t, s, path, unlocked()).Body.String()
	if strings.Contains(body, `hx-post="/actions/write"`) {
		awaitSubmit(t, s, post(t, s, "/actions/write", nil, unlocked()))
		t.Errorf("Staging offered a default write and reached %v", up.calls())
	}
	if strings.Contains(body, `href="/klyfts/flow"`) || strings.Contains(body, "Apply to Staging?") ||
		strings.Count(body, "Action data is unavailable.") != 2 {
		t.Error("broken Staging inputs must hold both actions without a launch URL or confirmation")
	}
	if strings.Count(body, `hx-post="/actions/write?target=a"`) != 1 ||
		strings.Count(body, `href="/klyfts/flow?target=a"`) != 1 || !strings.Contains(body, "Apply to Production?") {
		t.Fatal("expected a working Production row")
	}
	empty.Store(false)
	body = get(t, s, path, unlocked()).Body.String()
	const recovered = "/actions/write?target=b"
	if !strings.Contains(body, `hx-post="`+recovered+`"`) || !strings.Contains(body, `href="/klyfts/flow?target=b"`) ||
		!strings.Contains(body, "Apply to Staging?") || strings.Contains(body, "Action data is unavailable.") {
		t.Fatal("expected the recovered Staging row to offer target b")
	}
	awaitSubmit(t, s, post(t, s, recovered, nil, unlocked()))
	if paths := up.calls(); !slices.Equal(paths, []string{"/items", "/items", "/touch/b"}) {
		t.Errorf("unexpected requests: %v", paths)
	}
}

func TestActionInputIntentionalOmission(t *testing.T) {
	files := fixture()
	files["requests/write.toml"] = strings.Replace(files["requests/write.toml"], "required = true", `default = "a"`, 1)
	files["views/dash.toml"] = `
[[widget]]
type="table"
source="{{ ['', nil] }}"
[[widget.column]]
type="button"
label="Apply"
request="write"
input={target="{{ row }}"}
`
	up, _, _ := selectionSource(t)
	s := newServer(t, up, files)
	body := get(t, s, "/views/dash", unlocked()).Body.String()
	if strings.Count(body, `hx-post="/actions/write"`) != 2 {
		t.Fatal("both an empty string and a successful nil should allow the request default")
	}
}
