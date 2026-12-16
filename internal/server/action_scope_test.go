package server

import (
	"net/url"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
)

func TestHiddenFilterPreservesActionSource(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[element]]
type="text"
name="source"
default="a"
[[compute]]
target="{{ source }}"
[[element]]
type="toggle"
name="override"
[[element]]
type="text"
name="target"
visible="{{ override }}"
default="b"
[[widget]]
type="button"
label="Apply"
request="write"
pass=["target"]
`
	up, _, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	body := get(t, s, path, unlocked()).Body.String()
	if !strings.Contains(body, `data-action-filters="filter_source filter_override"`) || !strings.Contains(body, `hx-post="/actions/write?target=a"`) {
		t.Error("hidden filter dropped the source of the previous binding")
	}
	values := url.Values{"filter_source": {"c"}, "filter_override": {"true"}}
	body = post(t, s, path, values, unlocked()).Body.String()
	if !strings.Contains(body, `data-action-filters="filter_override filter_target"`) || !strings.Contains(body, `hx-post="/actions/write?target=b"`) {
		t.Error("visible replacement should end the source dependency")
	}
}

func TestInlineResponseShadowsFilters(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[element]]
type="text"
name="response"
default="a"
[[element]]
type="text"
name="http_status"
default="b"
[[request]]
[request.send]
path="/items"
[request.response]
success="{{ http_status == 200 && len(response.data) > 0 }}"
[request.output]
dest="{{ response.data[0].id }}"
code="{{ http_status }}"
[[widget]]
type="button"
label="Independent"
request="write"
input={target="{{ dest }}-{{ code }}"}
[[widget]]
type="button"
label="Outer"
request="write"
input={target="{{ response }}-{{ http_status }}"}
`
	up, _, _ := selectionSource(t)
	body := get(t, newServer(t, up, files), "/views/dash", unlocked()).Body.String()
	if !strings.Contains(body, `hx-post="/actions/write?target=a-200"`) || !strings.Contains(body, `hx-post="/actions/write?target=a-b"`) {
		t.Fatal("unexpected request values")
	}
	if strings.Count(body, `data-action-filters=`) != 1 || !strings.Contains(body, `data-action-filters="filter_response filter_http_status"`) {
		t.Error("the response and status inside the inline request must not depend on the outer controls")
	}
}

func TestInlinePhaseDependencies(t *testing.T) {
	up, _, _ := selectionSource(t)
	s := newServer(t, up, fixture())
	for _, tc := range []struct {
		name   string
		target *config.Request
		want   bool
	}{
		{"send reads outer", &config.Request{Send: config.Send{Path: "/items/{{ response }}"}}, true},
		{"response", &config.Request{Response: config.Response{Success: "{{ response.ok && http_status == 200 }}"}}, false},
		{"poll input", &config.Request{Poll: &config.Poll{Input: map[string]config.Expr{"id": "{{ response.id }}"}}}, false},
		{"poll send", &config.Request{Poll: &config.Poll{Send: &config.Send{Path: "/tasks/{{ response.id }}"}}}, false},
		{"poll result", &config.Request{Poll: &config.Poll{Until: "{{ poll.done }}", Success: "{{ http_status == 200 }}"}}, false},
		{"outer poll before polling", &config.Request{Response: config.Response{Success: "{{ poll }}"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := &config.UseRef{}
			call.Target = tc.target
			names := map[string]bool{"response": true, "http_status": true, "poll": true}
			if got := s.unavailableInput(call, names); got != tc.want {
				t.Errorf("unavailable %v, want %v", got, tc.want)
			}
			if len(names) != 3 {
				t.Error("inner scope modified caller")
			}
		})
	}
}

func TestInlineButtonResponseShadowsFilter(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[element]]
type="text"
name="response"
default="a"
[[widget]]
type="button"
label="Independent"
[widget.send]
path="/items"
[widget.response]
success="{{ len(response.data) > 0 }}"
[[widget]]
type="button"
label="Poll"
[widget.send]
path="/items"
[widget.poll]
until="{{ poll.done }}"
[widget.poll.send]
path="/tasks/{{ response.data[0].id }}"
[[widget]]
type="button"
label="Dependent"
[widget.send]
path="/items/{{ response }}"
`
	up, _, _ := selectionSource(t)
	body := get(t, newServer(t, up, files), "/views/dash", unlocked()).Body.String()
	if strings.Count(body, `data-action-filters="filter_response"`) != 1 {
		t.Error("only the button reading response before send should capture the filter")
	}
}

func TestWidgetFocusAfterFilterEdit(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = actionFilter + `
[[widget]]
type="button"
label="Apply"
request="write"
pass=["target"]
[[widget]]
type="button"
label="Confirm"
request="write"
input={target="other"}
confirm="Continue?"
[[widget]]
type="button"
label="Launch"
klyft="flow"
`
	up, _, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	before := get(t, s, path+"?target=a", unlocked()).Body.String()
	after := post(t, s, path, url.Values{"filter_target": {"b"}}, unlocked()).Body.String()
	for _, id := range []string{`id="action-w0"`, `id="action-w1"`, `id="action-w2"`} {
		if strings.Count(before, id) != 1 || strings.Count(after, id) != 1 {
			t.Errorf("missing stable focus target %s", id)
		}
	}
}
