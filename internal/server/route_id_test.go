package server

import (
	"html"
	"net/url"
	"path"
	"slices"
	"strings"
	"testing"
)

func TestActionRoutesPreserveUnitID(t *testing.T) {
	for _, id := range []string{"ops#east/apply", "ops?east/apply", "ops%2Feast/apply", "ops/east #1/更新?"} {
		t.Run(id, func(t *testing.T) {
			files := fixture()
			files["requests/ops.toml"] = "[send]\nmethod='POST'\npath='/root'"
			ns, name := path.Split(id)
			files[ns+"requests/"+name+".toml"] = "[send]\nmethod='POST'\npath='/east'"
			files["views/dash.toml"] = "[[widget]]\ntype='button'\nlabel='Apply east'\nrequest='" + id + "'"
			up := newUpstream(t)
			s := newServer(t, up, files)
			body := html.UnescapeString(get(t, s, "/views/dash", unlocked()).Body.String())
			_, after, ok := strings.Cut(body, `hx-post="/actions/`)
			raw, _, _ := strings.Cut(after, `"`)
			if !ok {
				t.Fatal("missing action")
			}
			// The browser sends the query but drops the fragment.
			u, err := url.Parse("/actions/" + raw)
			if err != nil {
				t.Fatal(err)
			}
			awaitSubmit(t, s, post(t, s, u.RequestURI(), nil, unlocked()))
			if got := up.calls(); !slices.Equal(got, []string{"/east"}) {
				t.Errorf("action %q reached %v, want only /east", raw, got)
			}
		})
	}
}

func TestNamespacedNavigationEscapesUnitIDs(t *testing.T) {
	const (
		dash = "/views/ops%23east/dash%3F"
		flow = "/klyfts/ops%23east/flow%3F%252F"
	)
	files := metaFixture()
	files["klyft.toml"] = strings.Replace(files["klyft.toml"], `view = "dash"`, `view = "ops#east/dash?"`, 1)
	files["ops#east/views/dash?.toml"] = `
[[element]]
name = "filter"
type = "text"
label = "Filter"
url = true

[[widget]]
type = "button"
label = "Open"
klyft = "ops#east/flow?%2F"

[[widget]]
type = "button"
label = "Write"
[widget.send]
method = "POST"
path = "/inline"
`
	files["ops#east/klyfts/flow?%2F.toml"] = "review=false\n" + files["klyfts/flow.toml"]
	s := newServer(t, newUpstream(t), files)
	if got := get(t, s, "/", unlocked()).Header().Get("Location"); got != dash {
		t.Errorf("index redirected to %q, want %q", got, dash)
	}
	check := func(path string, attrs ...string) string {
		t.Helper()
		body := html.UnescapeString(get(t, s, path, unlocked()).Body.String())
		for _, attr := range attrs {
			if !strings.Contains(body, attr) {
				t.Errorf("%s missing %s", path, attr)
			}
		}
		return body
	}
	check(dash, `href="`+dash+`"`, `hx-post="`+dash+`"`, `href="`+flow+`"`, `hx-post="/inline/ops%23east/dash%3F/action-1"`)
	w := post(t, s, dash, url.Values{"filter_filter": {"a b"}}, unlocked())
	if got := w.Header().Get("HX-Replace-Url"); got != dash+"?filter=a+b" {
		t.Errorf("filter location %q", got)
	}

	body := check(flow, `action="`+flow+`"`, `hx-post="`+flow+`/submit"`)
	values := url.Values{"s0_target": {"api"}}
	carryDisplay(body, values)
	run := awaitSubmit(t, s, post(t, s, flow+"/submit", values, unlocked()))
	check(flow+"/run/"+run, `href="`+flow+`/result/`+run+`"`)
	check(flow+"/result/"+run, `href="`+flow+`"`)
	s.runs.StartKlyft("pending", s.conf().Klyft["ops#east/flow?%2F"], "")
	if got := get(t, s, flow+"/result/pending", unlocked()).Header().Get("Location"); got != flow+"/run/pending" {
		t.Errorf("pending result redirected to %q", got)
	}
	check(flow+"/run/pending", `hx-get="`+flow+`/run/pending"`)
}
