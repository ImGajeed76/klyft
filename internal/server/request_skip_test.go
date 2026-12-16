package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

const switchableLookup = `
disabled="{{ !enabled }}"
[input]
enabled={}
source={}
[send]
path="/lookup"
[output]
dest="{{ response.data[0].id }}"
`

func TestNamedOptOutDuringCollection(t *testing.T) {
	const (
		wiring    = `input={enabled="{{ use_api }}", source="{{ items }}"}`
		byDefault = `input={source="{{ items }}"}`
		env       = "KLYFT_TEST_LOOKUP_ENABLED"
	)
	const derived = `
disabled="{{ !enabled }}"
[input]
source={}
intermediate={default="{{ len(source ?? []) > 0 ? 'on' : 'off' }}"}
enabled={default="{{ intermediate == 'on' }}"}
[send]
path="/lookup"
[output]
dest="{{ response.data[0].id }}"
`
	for _, tc := range []struct {
		name, request, call string
		independent         bool
		want                []string
	}{
		{"toggle", switchableLookup, wiring, true, []string{"/touch/manual"}},
		{"missing required", strings.Replace(switchableLookup, "source={}", "source={required=true}", 1), wiring, false, []string{"/touch/manual"}},
		{"unreliable switch", switchableLookup, `input={enabled="{{ len(items ?? []) > 0 }}"}`, false, []string{"/lookup", "/touch/a"}},
		{"unreliable caller", switchableLookup, wiring + "\ndisabled=\"{{ len(items ?? []) != 0 }}\"", false, []string{"/touch/manual"}},
		{"default chain", derived, byDefault, false, []string{"/lookup", "/touch/a"}},
		{"explicit beats default", derived, wiring, true, []string{"/touch/manual"}},
		{"environment beats default", strings.Replace(derived, "intermediate={", `intermediate={env="`+env+`",`, 1), byDefault, true, []string{"/touch/manual"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(env, "manual")
			files := fixture()
			files["requests/optional.toml"] = tc.request
			files["klyfts/flow.toml"] = `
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
[[step.request]]
use="optional"
` + tc.call + `
[[submit]]
use="write"
input={target="{{ dest }}"}
`
			checkBindingWrites(t, files, url.Values{"s0_use_api": {""}}, tc.independent, tc.want...)
		})
	}
}

func TestNamedOptOutKeepsDashboardAction(t *testing.T) {
	files := fixture()
	files["requests/optional.toml"] = switchableLookup
	files["views/dash.toml"] = `
[[request]]
use="read"
[[element]]
name="use_api"
type="toggle"
[[element]]
name="note"
type="text"
[[compute]]
dest="manual"
[[request]]
use="optional"
input={enabled="{{ use_api }}", source="{{ [items, note] }}"}
[[widget]]
type="button"
label="Apply"
request="write"
input={target="{{ dest }}"}
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	fail.Store(true)
	const path = "/views/dash"
	body := get(t, s, path, unlocked()).Body.String()
	if !strings.Contains(body, `hx-post="/actions/write?target=manual"`) || !slices.Equal(up.calls(), []string{"/items"}) {
		t.Errorf("expected independent manual action during outage and no lookup, saw %v", up.calls())
	}
	if !strings.Contains(body, `data-action-filters="filter_use_api"`) {
		t.Error("only the opt-out toggle can change this skipped request")
	}
	body = post(t, s, path, url.Values{"filter_use_api": {"true"}}, unlocked()).Body.String()
	if !strings.Contains(body, `hx-post="/actions/write?target=a"`) || !strings.Contains(body, `data-action-filters="filter_use_api filter_note"`) {
		t.Error("an active lookup must keep all input dependencies")
	}
}

// A request can only report a reliable opt-out once it has actually
// evaluated the switch. A preceding write can still turn it on.
func TestNamedOptOutWaitsForSubmit(t *testing.T) {
	files := fixture()
	files["requests/optional.toml"] = switchableLookup
	files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[step.compute]]
enabled=false
[[submit]]
[submit.send]
method="POST"
path="/touch/first"
[submit.output]
enabled="{{ len(response.data) > 0 }}"
[[submit]]
use="optional"
pass=["enabled"]
input={source="{{ items }}"}
`
	checkBindingWrites(t, files, url.Values{}, false, "/touch/first", "/lookup")
}
