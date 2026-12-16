package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestReviewNeedsReliableOptionLabel(t *testing.T) {
	const fallback = "{{ len(items ?? []) > 0 ? 'Production' : 'Staging' }} {{ option }}"
	for _, tc := range []struct {
		name, kind, key, label string
		outage                 bool
	}{
		{"automatic", "select", "a", fallback, true},
		{"manual", "radio", "b", fallback, true},
		{"expression error", "select", "a", "Production {{ option }}/{{ items[0].id }}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = `
[[request]]
use="read"
[[step]]
[[step.element]]
name="target"
type="` + tc.kind + `"
default="a"
options=["a", "b"]
option_label="` + tc.label + `"
[[submit]]
use="write"
pass=["target"]
`
			up, fail, empty := selectionSource(t)
			empty.Store(!tc.outage)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"s0_target": {tc.key}}
			if tc.name == "automatic" {
				values.Set("_auto_s0_target", "1")
			}
			fail.Store(tc.outage)
			carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
			fail.Store(tc.outage)
			body := nextStep(t, s, path, values, unlocked()).Body.String()
			if values.Has(reviewField) || !strings.Contains(body, "Unavailable") || strings.Contains(body, "Staging") {
				t.Error("review approved a label derived from a failed read")
			}
			if key, ok := hiddenField(body, "s0_target"); !ok || key != tc.key {
				t.Fatalf("expected verified key %q, got %q", tc.key, key)
			}
			_, automatic := hiddenField(body, "_auto_s0_target")
			if automatic != values.Has("_auto_s0_target") {
				t.Error("review changed manual/default selection")
			}
			empty.Store(false)
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
				t.Fatalf("wrote before showing corrected label: %v", up.calls())
			}
			body = w.Body.String()
			carryDisplay(body, values)
			if !strings.Contains(body, "Production "+tc.key) || !values.Has(reviewField) {
				t.Fatal("missing recovered review")
			}
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if got := up.calls(); !slices.Equal(got, []string{"/items", "/items", "/items", "/items", "/touch/" + tc.key}) {
				t.Fatalf("expected one confirmed write, got %v", got)
			}
		})
	}
}

func TestOptionLabelScopeOnReview(t *testing.T) {
	for _, tc := range []struct{ name, review, label, chosen, want string }{
		{"local label", "", "{{ option }}", "a", ">a</span>"},
		{"custom review", "[review]\nID=\"{{ target }}\"", "{{ len(items ?? []) }}", "a", ">a</span>"},
		{"unselected", "", "{{ len(items ?? []) }}", "", "not set"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["requests/read.toml"] += `option="{{ response.data }}"`
			files["klyfts/flow.toml"] = tc.review + `
[[request]]
use="read"
[[step]]
[[step.element]]
name="target"
type="select"
options=["a"]
option_label="` + tc.label + `"
[[submit]]
use="write"
input={target="{{ target ?? 'empty' }}"}
`
			up, fail, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"s0_target": {tc.chosen}}
			carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
			fail.Store(true)
			body := nextStep(t, s, path, values, unlocked()).Body.String()
			if !values.Has(reviewField) || !strings.Contains(body, tc.want) {
				t.Errorf("unrelated failed output blocked review or hid %q", tc.want)
			}
		})
	}
}

func TestOptionScopeOnLaterEdit(t *testing.T) {
	const localDisabled = "option.id == 'b'"
	for _, tc := range []struct {
		name, options, label, disabled string
		reads                          int
	}{
		{"local item", `[{id="a"}]`, "option.id", localDisabled, 0},
		{"outer list", `"{{ option }}"`, "option.id", localDisabled, 1},
		{"outer label", `[{id="a"}]`, "items[0].id", localDisabled, 1},
		{"outer disabled", `[{id="a"}]`, "option.id", "len(items) == 0", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["requests/read.toml"] += `option="{{ response.data }}"`
			files["forms/pick.toml"] = `
export=["target"]
[[request]]
use="read"
[[element]]
name="target"
type="select"
options=` + tc.options + `
option_key="{{ option.id }}"
option_label="{{ ` + tc.label + ` }}"
option_disabled="{{ ` + tc.disabled + ` }}"
`
			files["klyfts/flow.toml"] = `
[[step]]
form="pick"
[[step]]
[[step.element]]
name="notes"
type="text"
help="Target {{ target.id }}"
[[submit]]
use="write"
input={target="{{ target.id }}"}
`
			up, _, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"s0_target": {"a"}}
			carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
			nextStep(t, s, path, values, unlocked())
			for _, note := range []string{"n", "no", "not"} {
				before := len(up.calls())
				values.Set("s1_notes", note)
				body := post(t, s, path, values, unlocked()).Body.String()
				if !strings.Contains(body, "Target a") {
					t.Fatal("lost resolved target")
				}
				if got := up.calls()[before:]; len(got) != tc.reads {
					t.Fatalf("editing notes made %v, want %d reads", got, tc.reads)
				}
			}
		})
	}
}

func TestElementVisibilityOutageKeepsUntouchedDefault(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
review=false
[[request]]
use="read"
[[step]]
[[step.request]]
[step.request.send]
path="/items"
[step.request.output]
choices="{{ len(response.data) > 0 ? ['a','b'] : ['b'] }}"
[[step.element]]
name="target"
type="select"
visible="{{ len(items ?? []) == 0 }}"
options="{{ choices }}"
default="{{ choices[0] }}"
required=true
[[step]]
[[step.element]]
name="notes"
type="text"
[[submit]]
use="write"
input={target="{{ target ?? 'none' }}"}
`
	up, fail, empty := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{}
	carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
	body := nextStep(t, s, path, values, unlocked()).Body.String()
	if values.Get("_step") != "1" || strings.Contains(body, `name="s0_target"`) {
		t.Fatal("target should be hidden when advancing to Notes")
	}
	fail.Store(true)
	values.Set("s1_notes", "edited")
	body = post(t, s, path, values, unlocked()).Body.String()
	carryDisplay(body, values)
	for _, field := range []string{"s0_target", "_auto_s0_target"} {
		if key, ok := hiddenField(body, field); ok {
			t.Errorf("redraw saved a never-seen choice %s=%q", field, key)
			values.Set(field, key)
		}
	}
	empty.Store(true)
	values.Add(stepField, "0")
	body = post(t, s, path, values, unlocked()).Body.String()
	if !strings.Contains(body, `value="b" selected`) || !strings.Contains(body, `name="_auto_s0_target"`) || strings.Contains(body, "no longer available") {
		t.Fatal("first genuine display should follow the current default b")
	}
}
