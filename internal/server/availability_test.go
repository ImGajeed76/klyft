package server

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestRunRequiresReliableAnswers(t *testing.T) {
	for _, tc := range []struct {
		name, rule string
		automatic  bool
	}{
		{"default", `default="{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"`, true},
		{"required", `required="{{ len(items ?? []) > 0 }}"`, false},
	} {
		for _, review := range []bool{false, true} {
			t.Run(tc.name+"/review="+strconv.FormatBool(review), func(t *testing.T) {
				files := fixture()
				files["klyfts/flow.toml"] = "review=" + strconv.FormatBool(review) + `
[[step]]
[[step.request]]
use="read"
[[step.element]]
name="target"
type="text"
` + tc.rule + `
[[submit]]
use="write"
input={target="{{ target == '' ? 'empty' : target }}"}
`
				up, fail, _ := selectionSource(t)
				s := newServer(t, up, files)
				const path = "/klyfts/flow"
				values := url.Values{"s0_target": {"a"}}
				if tc.automatic {
					values.Set("_auto_s0_target", "1")
				}
				carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
				if review {
					values.Add("_step", "1")
					carryDisplay(post(t, s, path, values, unlocked()).Body.String(), values)
					if !values.Has("_review") {
						t.Fatal("did not reach review")
					}
				}
				if !tc.automatic {
					values.Set("s0_target", "")
				}
				for range 2 {
					fail.Store(true)
					w := post(t, s, path+"/submit", values, unlocked())
					if w.Header().Get("HX-Trigger") != "" {
						awaitSubmit(t, s, w)
						t.Fatalf("submitted during outage: %v", up.calls())
					}
					body := w.Body.String()
					if !strings.Contains(body, "Could not load the form") {
						t.Fatal("missing outage notice")
					}
					carryDisplay(body, values)
				}
				// A recovered automatic answer must be shown even when
				// the last form is itself the only review.
				if tc.automatic && !review {
					values.Set("s0_target", "fallback")
					w := post(t, s, path+"/submit", values, unlocked())
					if w.Header().Get("HX-Trigger") != "" || !strings.Contains(w.Body.String(), `value="a"`) {
						t.Fatal("expected the recovered automatic answer before writing")
					}
					carryDisplay(w.Body.String(), values)
				}
				values.Set("s0_target", "a")
				if review {
					w := post(t, s, path+"/submit", values, unlocked())
					carryDisplay(w.Body.String(), values)
					if w.Header().Get("HX-Trigger") != "" || !values.Has(reviewField) {
						t.Fatal("expected recovered review before writing")
					}
				}
				awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
				if calls := up.calls(); calls[len(calls)-1] != "/touch/a" {
					t.Fatalf("recovery: %v", calls)
				}
			})
		}
	}
}

func TestInlineReadPreservesDependencyFailures(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[step.request]]
[step.request.send]
path="/policy"
[step.request.output]
available="{{ len(items ?? []) > 0 && len(response.data) > 0 }}"
items="{{ response.data }}"
[[step.element]]
name="independent"
type="select"
options="{{ map(items, .id) }}"
[[step.element]]
name="show_target"
type="toggle"
default="{{ available }}"
[[step.element]]
name="target"
type="select"
visible="{{ show_target }}"
options=["a","b"]
[[submit]]
use="write"
input={target="{{ target ?? 'fallback' }}"}
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_target": {"a"}, "s0_show_target": {"", "true"}, "_auto_s0_show_target": {"1"}, "s0_independent": {"b"}}
	body := get(t, s, path, unlocked()).Body.String()
	for range 2 {
		carryDisplay(body, values)
		fail.Store(true)
		w := post(t, s, path+"/submit", values, unlocked())
		if w.Header().Get("HX-Trigger") != "" {
			awaitSubmit(t, s, w)
			t.Fatalf("submitted during outage: %v", up.calls())
		}
		body = w.Body.String()
		if key, ok := hiddenField(body, "s0_target"); !ok || key != "a" || !strings.Contains(body, `value="b" selected`) {
			t.Fatal("lost prior selection or independent output")
		}
		values.Set("s0_show_target", "")
	}
	if !slices.Equal(up.calls(), []string{"/items", "/policy", "/items", "/policy", "/items", "/policy"}) {
		t.Fatalf("expected both explicit reads every time: %v", up.calls())
	}
	carryDisplay(body, values)
	w := post(t, s, path+"/submit", values, unlocked())
	if !strings.Contains(w.Body.String(), `value="a" selected`) {
		t.Fatal("expected restored target after recovery")
	}
}

func TestManualAnswerReplacesFailedBinding(t *testing.T) {
	files := fixture()
	files["requests/read.toml"] += "\n" + `show_target="{{ len(response.data) > 0 }}"`
	files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[step.element]]
name="show_target"
type="toggle"
default="{{ show_target }}"
[[step.element]]
name="target"
type="select"
visible="{{ show_target }}"
options=["a","b"]
[[submit]]
use="write"
input={target="{{ target ?? 'fallback' }}"}
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_show_target": {""}}
	carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
	carryDisplay(post(t, s, path, values, unlocked()).Body.String(), values)
	fail.Store(true)
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") == "" {
		t.Fatal("manual answer still depends on failed read")
	}
	awaitSubmit(t, s, w)
	if calls := up.calls(); calls[len(calls)-1] != "/touch/fallback" {
		t.Fatalf("manual override: %v", calls)
	}
}

// An inline step exports its reads directly. Submit wiring must honor the
// same outage as a control default derived from that read.
func TestRunRequiresReliableWiring(t *testing.T) {
	for _, tc := range []struct{ name, submit string }{
		{"named", `use="write"
input={target="{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"}`},
		{"later submit", `use="write"
input={target="first"}
[[compute]]
dest="{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"
[[submit]]
use="write"
input={target="{{ dest }}"}`},
		{"inline", `[submit.send]
method="POST"
path="/touch/{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[submit]]
` + tc.submit
			up, fail, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{}
			carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
			fail.Store(true)
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
				t.Fatalf("submitted during outage: %v", up.calls())
			}
			if !strings.Contains(w.Body.String(), "Could not load the form") {
				t.Fatal("missing outage notice")
			}
			carryDisplay(w.Body.String(), values)
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if calls := up.calls(); calls[len(calls)-1] != "/touch/a" {
				t.Fatalf("recovery: %v", calls)
			}
		})
	}
}
