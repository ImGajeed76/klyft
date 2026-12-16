package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestFailedAutomaticFilterCannotBecomeManual(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[request]]
use="read"
[[element]]
name="target"
type="text"
url=true
default="{{ len(items ?? []) > 0 ? 'b' : 'a' }}"
[[widget]]
type="button"
label="Apply"
request="write"
pass=["target"]
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	values := url.Values{"filter_target": {"b"}, "_auto_filter_target": {"1"}}
	if got := post(t, s, path, values, unlocked()).Header().Get("HX-Replace-Url"); got != path+"?target=b" {
		t.Fatalf("healthy default missing from bookmark: %q", got)
	}
	fail.Store(true)
	w := post(t, s, path, values, unlocked())
	location := w.Header().Get("HX-Replace-Url")
	if location != path || strings.Contains(w.Body.String(), `hx-post="/actions/write`) {
		t.Errorf("unavailable default added to bookmark or action: %q", location)
	}
	fail.Store(true)
	body := get(t, s, location, unlocked()).Body.String()
	if strings.Contains(body, `hx-post="/actions/write`) || !strings.Contains(body, `name="_auto_filter_target"`) {
		t.Error("reopening the URL during the outage treated the fallback as an edit")
	}
	if body := get(t, s, location, unlocked()).Body.String(); !strings.Contains(body, `hx-post="/actions/write?target=b"`) {
		t.Error("reopening the URL after recovery lost the actual default")
	}
	for _, explicit := range []string{"", "manual"} {
		fail.Store(true)
		w := post(t, s, path, url.Values{"filter_target": {explicit}}, unlocked())
		if got := w.Header().Get("HX-Replace-Url"); got != path+"?target="+explicit {
			t.Errorf("lost edit %q: %q", explicit, got)
		}
	}
}

func TestHiddenFailedFilterDoesNotBookmarkFallback(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[request]]
use="read"
[[element]]
name="target"
type="text"
visible="{{ len(items ?? []) > 0 }}"
url=true
default="{{ len(items ?? []) > 0 ? 'b' : 'a' }}"
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	values := url.Values{"filter_target": {"a"}, "_auto_filter_target": {"1"}}
	fail.Store(true)
	w := post(t, s, path, values, unlocked())
	if got := w.Header().Get("HX-Replace-Url"); got != path {
		t.Errorf("hidden automatic fallback became explicit in %q", got)
	}
	values.Del("_auto_filter_target")
	fail.Store(true)
	if got := post(t, s, path, values, unlocked()).Header().Get("HX-Replace-Url"); got != path+"?target=a" {
		t.Errorf("hidden manual value lost: %q", got)
	}
}

func TestSkippedRequestLeavesIndependentTarget(t *testing.T) {
	const start = `
review=false
[[step]]
[[step.request]]
use="read"
[[step.element]]
name="use_api"
type="toggle"
default=false
[[step.compute]]
dest="manual"
`
	const write = `
[[submit]]
use="write"
input={target="{{ dest }}"}
`
	const lookup = `
[step.request.send]
path="/lookup/{{ len(items ?? []) }}"
[step.request.output]
dest="{{ response.data[0].id }}"
`
	for _, tc := range []struct{ name, call string }{
		{"named submit", `
[[submit]]
use="off"
input={source="{{ items }}"}
`},
		{"named collection", `
[[step.request]]
use="off"
input={source="{{ items }}"}
`},
		{"inline literal", `
[[step.request]]
disabled="{{ true }}"
` + lookup},
		{"inline opt out", `
[[step.request]]
disabled="{{ !use_api }}"
` + lookup},
		{"named opt out", `
[[step.request]]
use="optional"
disabled="{{ !use_api }}"
input={source="{{ items }}"}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["requests/optional.toml"] = `
[input]
source={required=true}
[send]
path="/lookup"
[output]
dest="{{ response.data[0].id }}"
`
			files["requests/off.toml"] = `disabled="{{ true }}"` + files["requests/optional.toml"]
			files["klyfts/flow.toml"] = start + tc.call + write
			checkBindingWrites(t, files, url.Values{"s0_use_api": {""}}, true, "/touch/manual")
		})
	}

	t.Run("unreliable opt out", func(t *testing.T) {
		files := fixture()
		files["klyfts/flow.toml"] = start + `
[[step.request]]
disabled="{{ len(items ?? []) == 0 }}"
` + lookup + write
		checkBindingWrites(t, files, url.Values{"s0_use_api": {""}}, false, "/lookup/2", "/touch/a")
	})
}

func TestSkippedLookupKeepsViewAction(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[request]]
use="read"
[[element]]
name="use_api"
type="toggle"
[[compute]]
dest="manual"
[[request]]
disabled="{{ !use_api }}"
[request.send]
path="/lookup/{{ len(items ?? []) }}"
[request.output]
dest="{{ response.data[0].id }}"
[[widget]]
type="button"
label="Apply"
request="write"
input={target="{{ dest }}"}
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	fail.Store(true)
	body := get(t, s, "/views/dash", unlocked()).Body.String()
	if !strings.Contains(body, `hx-post="/actions/write?target=manual"`) || !slices.Equal(up.calls(), []string{"/items"}) {
		t.Errorf("optional lookup blocked the independent button or made a request: %v", up.calls())
	}
}
