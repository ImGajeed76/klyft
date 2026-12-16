package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestUnavailableLabelsHoldViewActions(t *testing.T) {
	const field = "target"
	for _, tc := range []struct {
		kind, target, route string
		keys                []string
	}{
		{"select", field, "a", []string{"a"}},
		{"radio", field, "b", []string{"b"}},
		{"multiselect", "join(target, '-')", "a-b", []string{"a", "b"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			files := fixture()
			files["views/dash.toml"] = `
[[request]]
use="read"
[[element]]
type="` + tc.kind + `"
name="target"
options=["a","b"]
option_label="{{ len(items ?? []) > 0 ? 'Production' : 'Staging' }} {{ option }}"
url=true
[[widget]]
type="button"
label="Apply"
request="write"
input={target="{{ ` + tc.target + ` }}"}
[[widget]]
type="button"
label="Independent"
request="write"
input={target="other"}
`
			up, fail, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/views/dash"
			values := url.Values{"filter_target": tc.keys}
			bookmark := path + "?" + url.Values{field: tc.keys}.Encode()
			apply := `hx-post="/actions/write?target=` + tc.route + `"`
			fail.Store(true)
			body := get(t, s, bookmark, unlocked()).Body.String()
			if strings.Contains(body, "Staging") || !strings.Contains(body, "Could not load option labels") {
				t.Error("failed labels were displayed as real names or lacked an explanation")
			}
			if strings.Contains(body, apply) || !strings.Contains(body, `hx-post="/actions/write?target=other"`) {
				t.Error("only the dependent action should pause while labels are missing")
			}
			for _, key := range tc.keys {
				if !strings.Contains(body, `type="hidden" name="filter_target" value="`+key+`"`) {
					t.Errorf("did not retain key %s while labels were missing", key)
				}
			}
			w := post(t, s, path, values, unlocked())
			body = w.Body.String()
			if !strings.Contains(body, "Production "+tc.keys[0]) || !strings.Contains(body, apply) || w.Header().Get("HX-Replace-Url") != bookmark {
				t.Error("healthy redraw should restore the actual labels, destination and bookmark")
			}
		})
	}
}

func TestUnavailableLabelsWithoutReview(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
review=false
[[request]]
use="read"
[[step]]
[[step.element]]
type="select"
name="target"
options=["a","b"]
option_label="{{ len(items ?? []) > 0 ? 'Production' : 'Staging' }} {{ option }}"
[[submit]]
use="write"
pass=["target"]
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
		t.Fatalf("unavailable label accepted on Run: %v", up.calls())
	}
	if strings.Contains(w.Body.String(), "Staging") || !strings.Contains(w.Body.String(), "Could not load option labels") {
		t.Error("Run should report the unavailable label without showing the fallback")
	}
	carryDisplay(w.Body.String(), values)
	w = post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" {
		awaitSubmit(t, s, w)
		t.Fatalf("recovery submitted without first showing the restored label: %v", up.calls())
	}
	body := w.Body.String()
	carryDisplay(body, values)
	if !strings.Contains(body, "Production a") {
		t.Fatal("corrected label not shown")
	}
	awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
	if got := up.calls(); !slices.Equal(got, []string{"/items", "/items", "/items", "/items", "/touch/a"}) {
		t.Errorf("expected only one write to the restored target, got %v", got)
	}
}
