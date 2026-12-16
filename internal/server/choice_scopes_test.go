package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestSelectionRemovalDuringVisibilityOutage(t *testing.T) {
	for _, tc := range []struct{ name, rule string }{
		{"independent list", ""},
		{"unavailable item rule", `option_disabled="{{ len(items ?? []) == 1 }}"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkRemovalDuringVisibilityOutage(t, tc.rule)
		})
	}
}

func checkRemovalDuringVisibilityOutage(t *testing.T, rule string) {
	t.Helper()
	files := fixture()
	files["klyfts/flow.toml"] = `
review=false
[[request]]
use="read"
[[step]]
visible="{{ len(items ?? []) != 1 }}"
[[step.request]]
[step.request.send]
path="/items"
[step.request.output]
choices="{{ map(response.data, .id) }}"
[[step.element]]
name="target"
type="select"
required=true
options="{{ choices }}"
` + rule + `
default="a"
[[step.element]]
name="retry"
type="radio"
options="{{ map(items ?? [], .id) }}"
default="b"
[[step]]
[[step.element]]
name="notes"
type="text"
[[submit]]
use="write"
pass=["target"]
`
	up, fail, empty := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_target": {"a"}, "_auto_s0_target": {"1"}, "s0_retry": {"b"}, "_auto_s0_retry": {"1"}}
	carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
	nextStep(t, s, path, values, unlocked())
	if values.Get("_step") != "1" {
		t.Fatal("expected Notes")
	}

	// Only the first read fails. The second read independently proves
	// that target disappeared, while retry still needs the first list.
	fail.Store(true)
	empty.Store(true)
	values.Set("s1_notes", "edited")
	body := post(t, s, path, values, unlocked()).Body.String()
	for field, want := range map[string]string{"s0_target": "", "s0_retry": "b", "_auto_s0_retry": "1"} {
		got, ok := hiddenField(body, field)
		if !ok || got != want {
			t.Errorf("outage: %s=%q (present %t), want %q", field, got, ok, want)
		}
		values.Set(field, got)
	}
	if _, ok := hiddenField(body, "_auto_s0_target"); ok {
		t.Error("removed selection still follows its default")
	} else {
		values.Del("_auto_s0_target")
	}

	empty.Store(false)
	carryDisplay(body, values)
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" {
		awaitSubmit(t, s, w)
		t.Fatalf("recovery submitted the removed choice: %v", up.calls())
	}
	if step, _ := hiddenField(w.Body.String(), "_step"); step != "0" {
		t.Error("expected to choose a new target after recovery")
	}
}

func TestOptionScopeDuringOutage(t *testing.T) {
	for _, tc := range []struct {
		name, options, disabled string
		independent             bool
	}{
		{"local item", `[{id="a"}]`, "option.id == 'b'", true},
		{"outer list", `"{{ option ?? [] }}"`, "option.id == 'b'", false},
		{"other dependency", `[{id="a"}]`, "option.id == 'b' || len(items ?? []) == 1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["requests/read.toml"] += `option="{{ response.data }}"`
			files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[step.element]]
name="target"
type="select"
options=` + tc.options + `
option_key="{{ option.id }}"
option_disabled="{{ ` + tc.disabled + ` }}"
[[submit]]
use="write"
input={target="{{ target.id }}"}
`
			up, fail, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"s0_target": {"a"}}
			carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
			fail.Store(true)
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
			}
			if tc.independent {
				if !slices.Equal(up.calls(), []string{"/items", "/items", "/touch/a"}) {
					t.Errorf("unrelated output named option blocked local item: %v", up.calls())
				}
			} else if !slices.Equal(up.calls(), []string{"/items", "/items"}) || !strings.Contains(w.Body.String(), choiceLoadError) {
				t.Errorf("expected unavailable list and no write: %v", up.calls())
			}
		})
	}
}

func TestUnavailableEligibilityRetainsOnlyPresentKeys(t *testing.T) {
	for _, tc := range []struct {
		name, rule string
		outage     bool
	}{
		{"source failure", "len(items ?? []) == 1", true},
		{"expression failure", "items[0].id == 'x'", false},
	} {
		t.Run(tc.name, func(t *testing.T) { checkEligibilityRecovery(t, tc.rule, tc.outage) })
	}
}

func checkEligibilityRecovery(t *testing.T, rule string, outage bool) {
	t.Helper()
	files := fixture()
	files["views/dash.toml"] = `
[[request]]
use="read"
[[request]]
[request.send]
path="/items"
[request.output]
choices="{{ len(response.data) == 0 ? ['b'] : ['a','b'] }}"
[[element]]
name="target"
type="multiselect"
url=true
default=["a","b"]
options="{{ choices }}"
option_disabled="{{ ` + rule + ` }}"
[[widget]]
type="button"
label="Apply"
request="write"
input={target="{{ join(target ?? [], '-') }}"}
`
	up, fail, empty := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	values := url.Values{"filter_target": {"a", "b"}, "_auto_filter_target": {"1"}}
	// Eligibility is unknown for b, but membership is known for both.
	fail.Store(outage)
	empty.Store(true)
	w := post(t, s, path, values, unlocked())
	body := w.Body.String()
	if w.Header().Get("HX-Replace-Url") != path+"?target=b" ||
		strings.Contains(body, `name="_auto_filter_target"`) ||
		strings.Contains(body, `name="filter_target" value="a"`) ||
		!strings.Contains(body, `name="filter_target" value="b"`) {
		t.Errorf("ineligible data kept a removed key or lost a retry key: %q", w.Header().Get("HX-Replace-Url"))
	}
	if strings.Contains(body, `hx-post="/actions/write`) {
		t.Fatal("unknown eligibility allowed a write")
	}
	empty.Store(false)
	body = get(t, s, w.Header().Get("HX-Replace-Url"), unlocked()).Body.String()
	if !strings.Contains(body, `hx-post="/actions/write?target=b"`) {
		t.Error("recovery should preserve b alone even when a reappears")
	}
}
