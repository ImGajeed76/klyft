package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

// Carry the same information as the rendered form. In particular a remembered
// answer can be posted while its control is hidden.
func carryDisplay(body string, values url.Values) {
	for _, name := range []string{"_step", "_confirmed", "_review", "_shown_0", "_shown_1", "_shown_2"} {
		if value, ok := hiddenField(body, name); ok {
			values.Set(name, value)
		} else {
			values.Del(name)
		}
	}
}

func TestRunShowsNewlyVisibleControl(t *testing.T) {
	for _, remembered := range []string{"", "green"} {
		t.Run("previous="+remembered, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.element]]
type="text"
name="mode"
[[step.element]]
type="select"
name="target"
visible="{{ mode == 'advanced' }}"
required=true
options=["blue","green"]
default="blue"
[button]
confirm="Apply?"
[[submit]]
use="write"
input={target="{{ target ?? 'fallback' }}"}
`
			up := newUpstream(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"_step": {"0"}, "s0_mode": {"basic"}}
			if remembered != "" {
				values.Set("s0_target", remembered)
			}
			body := post(t, s, path, values, unlocked()).Body.String()
			if strings.Contains(body, `id="e-s0_target"`) || !strings.Contains(body, path+"/submit") {
				t.Fatal("expected only mode and Run")
			}
			carryDisplay(body, values)
			values.Set("s0_mode", "advanced")
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
				t.Fatalf("submitted unseen choice: %v", up.calls())
			}
			body = w.Body.String()
			if !strings.Contains(body, `role="alert" tabindex="-1"`) {
				t.Fatal("expected a focusable refusal notice")
			}
			if !strings.Contains(body, `id="e-s0_target"`) || !strings.Contains(body, "Nothing was submitted") || len(up.calls()) != 0 {
				t.Fatal("expected Target before any write")
			}
			carryDisplay(body, values)
			values.Set("s0_target", "green")
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if !slices.Equal(up.calls(), []string{"/touch/green"}) {
				t.Errorf("expected one explicit choice, got %v", up.calls())
			}
		})
	}
}

func TestRunRefusesVanishedStepZero(t *testing.T) {
	for _, mode := range []string{"empty", "outage"} {
		t.Run(mode, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = `
review=false
[[request]]
use="read"
[[step]]
visible="{{ len(items ?? []) > 0 }}"
[[step.element]]
name="target"
type="select"
required=true
options="{{ map(items, .id) }}"
[button]
confirm="Apply?"
[[submit]]
use="write"
input={target="{{ target ?? 'fallback' }}"}
`
			up, fail, empty := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			body := get(t, s, path, unlocked()).Body.String()
			if !strings.Contains(body, `name="s0_target"`) || !strings.Contains(body, `value="a"`) || !strings.Contains(body, path+"/submit") {
				t.Fatal("missing initial step")
			}
			values := url.Values{"s0_target": {"a"}}
			for range 2 {
				carryDisplay(body, values)
				fail.Store(mode == "outage")
				empty.Store(mode == "empty")
				w := post(t, s, path+"/submit", values, unlocked())
				if w.Header().Get("HX-Trigger") != "" {
					awaitSubmit(t, s, w)
					t.Fatalf("run started after only step disappeared: %v", up.calls())
				}
				body = w.Body.String()
				if !strings.Contains(body, "Nothing was submitted") {
					t.Error("missing changed form notice")
				}
				if mode == "empty" {
					break
				}
			}
			empty.Store(false)
			carryDisplay(body, values)
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" || !strings.Contains(w.Body.String(), `id="e-s0_target"`) {
				t.Fatal("restored target must be shown again")
			}
			carryDisplay(w.Body.String(), values)
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if calls := up.calls(); calls[len(calls)-1] != "/touch/a" {
				t.Errorf("lost choice after recovery: %v", calls)
			}
		})
	}
}

// A retry must not approve a fallback just because two reads in a row failed.
func TestRunWaitsForHiddenControlToRecover(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[step.element]]
name="target"
type="select"
visible="{{ len(items ?? []) > 0 }}"
options="{{ map(items, .id) }}"
[[submit]]
use="write"
input={target="{{ target ?? 'fallback' }}"}
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_target": {"a"}}
	body := get(t, s, path, unlocked()).Body.String()
	for range 2 {
		carryDisplay(body, values)
		fail.Store(true)
		w := post(t, s, path+"/submit", values, unlocked())
		if w.Header().Get("HX-Trigger") != "" {
			awaitSubmit(t, s, w)
			t.Fatalf("ran during outage: %v", up.calls())
		}
		body = w.Body.String()
		if key, ok := hiddenField(body, "s0_target"); !ok || key != "a" {
			t.Fatal("lost the target during the outage")
		}
	}
	carryDisplay(body, values)
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" || !strings.Contains(w.Body.String(), `value="a" selected`) {
		t.Fatal("expected to see the restored choice before submitting")
	}
}

func TestRunWaitsForAutomaticVisibilityToRecover(t *testing.T) {
	for _, mode := range []string{"automatic", "edited"} {
		t.Run(mode, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[step.element]]
name="show_target"
type="toggle"
default="{{ len(items ?? []) > 0 }}"
[[step.element]]
name="target"
type="select"
visible="{{ show_target }}"
options="{{ map(items, .id) }}"
[[submit]]
use="write"
input={target="{{ target ?? 'fallback' }}"}
`
			up, fail, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"s0_target": {"a"}, "s0_show_target": {"", "true"}, "_auto_s0_show_target": {"1"}}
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
				if key, ok := hiddenField(body, "s0_target"); !ok || key != "a" {
					t.Fatal("lost selection during outage")
				}
				if _, ok := hiddenField(body, "_auto_s0_show_target"); !ok {
					t.Fatal("lost automatic marker")
				}
				values.Set("s0_show_target", "")
			}
			carryDisplay(body, values)
			want := "/touch/a"
			if mode == "edited" {
				values.Del("_auto_s0_show_target")
				fail.Store(true)
				want = "/touch/fallback"
			} else {
				w := post(t, s, path+"/submit", values, unlocked())
				if w.Header().Get("HX-Trigger") != "" || !strings.Contains(w.Body.String(), `value="a" selected`) {
					t.Fatal("expected to review the recovered choice")
				}
				carryDisplay(w.Body.String(), values)
				values.Add("s0_show_target", "true")
			}
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if calls := up.calls(); calls[len(calls)-1] != want {
				t.Fatalf("got %v, want %s", calls, want)
			}
		})
	}
}
