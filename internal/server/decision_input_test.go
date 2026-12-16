package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

// An empty, successful response is safe to use. Indexing its first item
// fails, so the recovered value needs to be seen before it can be used.
func TestAutomaticLookupRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, control, recovered string
		review                   bool
	}{
		{"direct text", `type="text"`, `value="a"`, false},
		{"direct choice", `type="select"
options=["a"]
option_label="Production {{ option }}"`, "Production a", false},
		{"review", `type="text"`, ">a</span>", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			source := `
[[request]]
use="read"
[[step]]
[[step.element]]
name="target"
default="{{ items[0].id }}"
disabled="{{ true }}"
` + tc.control + `
[[submit]]
use="write"
pass=["target"]
`
			if !tc.review {
				source = "review=false\n" + source
			}
			files["klyfts/flow.toml"] = source
			up, _, empty := selectionSource(t)
			empty.Store(true)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{}
			collect := func(body string) {
				carryDisplay(body, values)
				for _, field := range []string{"s0_target", "_auto_s0_target"} {
					if value, ok := hiddenField(body, field); ok {
						values.Set(field, value)
					} else {
						values.Del(field)
					}
				}
			}
			collect(get(t, s, path, unlocked()).Body.String())
			if tc.review {
				body := nextStep(t, s, path, values, unlocked()).Body.String()
				collect(body)
				if values.Has(reviewField) || !strings.Contains(body, "Unavailable") {
					t.Error("review approved an unresolved default")
				}
			}
			empty.Store(false)
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
				t.Fatalf("wrote before displaying the recovered target: %v", up.calls())
			}
			body := w.Body.String()
			if !strings.Contains(body, tc.recovered) {
				t.Fatalf("missing recovered target %q", tc.recovered)
			}
			collect(body)
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			want := []string{"/items", "/items", "/items", "/touch/a"}
			if tc.review {
				want = append([]string{"/items"}, want...)
			}
			if !slices.Equal(up.calls(), want) {
				t.Fatalf("unexpected reads or writes: %v", up.calls())
			}
		})
	}
}

func TestFormLookupRecovery(t *testing.T) {
	for _, tc := range []struct{ name, compute, wiring, inputs string }{
		{"compute", "[[compute]]\nproject=\"{{ items[0].id }}\"", `pass=["project"]`, "project={}"},
		{"step input", "", `input={project="{{ items[0].id }}"}`, "project={}"},
		{"input default", "", `input={source="{{ items }}"}`, `source={}
project={default="{{ source[0].id }}"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = `
[[request]]
use="read"
` + tc.compute + `
[[step]]
form="pick"
` + tc.wiring + `
[[submit]]
use="write"
pass=["target"]
`
			files["forms/pick.toml"] = `
export=["target"]
[input]
` + tc.inputs + `
[[element]]
type="select"
name="target"
options=["a"]
default="a"
option_label="{{ project == 'a' ? 'Production' : 'Staging' }} {{ option }}"
`
			up, _, empty := selectionSource(t)
			empty.Store(true)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"s0_target": {"a"}, "_auto_s0_target": {"1"}}
			body := get(t, s, path, unlocked()).Body.String()
			if key, ok := hiddenField(body, "s0_target"); !ok || key != "a" || strings.Contains(body, "Staging a") {
				t.Error("expected a held key without a misleading label")
			}
			carryDisplay(body, values)
			body = nextStep(t, s, path, values, unlocked()).Body.String()
			if values.Has(reviewField) || !strings.Contains(body, "Unavailable") || strings.Contains(body, "Staging a") {
				t.Error("review approved an unresolved label")
			}
			empty.Store(false)
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
				t.Fatalf("wrote before displaying recovered label: %v", up.calls())
			}
			carryDisplay(w.Body.String(), values)
			if !values.Has(reviewField) || !strings.Contains(w.Body.String(), "Production a") {
				t.Fatal("expected recovered label and approval")
			}
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if got := up.calls(); !slices.Equal(got, []string{"/items", "/items", "/items", "/items", "/touch/a"}) {
				t.Fatalf("unexpected reads or writes: %v", got)
			}
		})
	}
}

func TestFilterLookupRecovery(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[request]]
use="read"
[[element]]
type="text"
name="target"
url=true
default="{{ items[0].id }}"
[[widget]]
type="button"
label="Apply"
request="write"
pass=["target"]
`
	up, _, empty := selectionSource(t)
	empty.Store(true)
	s := newServer(t, up, files)
	const path = "/views/dash"
	values := url.Values{"filter_target": {""}, "_auto_filter_target": {"1"}}
	w := post(t, s, path, values, unlocked())
	if w.Header().Get("HX-Replace-Url") != path || strings.Contains(w.Body.String(), `hx-post="/actions/write`) {
		t.Error("failed filter value reached bookmark or action")
	}
	if !strings.Contains(post(t, s, path, url.Values{"filter_target": {"b"}}, unlocked()).Body.String(), `hx-post="/actions/write?target=b"`) {
		t.Error("manual edit must replace the failed default")
	}
	empty.Store(false)
	if !strings.Contains(post(t, s, path, values, unlocked()).Body.String(), `hx-post="/actions/write?target=a"`) {
		t.Error("expected action on recovered target")
	}
}
