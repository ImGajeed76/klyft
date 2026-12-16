package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// A failed options read and a successful empty list are distinct states.
func selectionSource(t *testing.T) (*upstream, *atomic.Bool, *atomic.Bool) {
	t.Helper()
	var fail, empty atomic.Bool
	up := &upstream{}
	up.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up.mu.Lock()
		up.paths = append(up.paths, r.URL.Path)
		up.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		body := `{"data":[{"id":"a"},{"id":"b"}]}`
		if r.URL.Path == "/items" {
			switch {
			case fail.Swap(false):
				http.Error(w, "source offline", http.StatusServiceUnavailable)
				return
			case empty.Load():
				body = `{"data":[]}`
			}
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(up.Close)
	return up, &fail, &empty
}

func TestOptionLoadFailureRetainsKeys(t *testing.T) {
	for _, tc := range []struct {
		name, control, extra string
		keys                 []string
	}{
		{"optional", "select", "", []string{"a"}},
		{"required", "select", "required=true", []string{"a"}},
		{"automatic", "radio", "default='a'", []string{"a"}},
		{"multi", "multiselect", "", []string{"a", "b"}},
		{"disabled", "select", "disabled='{{ true }}'", []string{"a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["forms/pick.toml"] = `
[[request]]
use="read"
[[compute]]
choices="{{ items ?? [] }}"
[[element]]
name="target"
type="` + tc.control + `"
options="{{ map(choices, .id) }}"
` + tc.extra + `
[output]
chosen="{{ target }}"
`
			target := "chosen"
			if tc.control == "multiselect" {
				target = "join(chosen, '-')"
			}
			files["klyfts/flow.toml"] = `
review=false
[[step]]
form="pick"
[[step]]
[[step.element]]
type="text"
name="notes"
[[submit]]
[submit.send]
method="POST"
path="/apply/{{ ` + target + ` }}"
`
			up, fail, empty := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"_step": {"1"}, "s0_target": tc.keys, "s1_notes": {"test"}}
			carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
			values.Set("_step", "1")
			if tc.name == "automatic" {
				values.Set("_auto_s0_target", "1")
			}
			checkKeys := func(body string) {
				t.Helper()
				for _, key := range tc.keys {
					if !strings.Contains(body, `type="hidden" name="s0_target" value="`+key+`"`) {
						t.Errorf("lost posted key %q", key)
					}
				}
				if tc.name == "automatic" && !strings.Contains(body, "_auto_s0_target") {
					t.Error("lost automatic marker")
				}
			}
			fail.Store(true)
			body := post(t, s, path, values, unlocked()).Body.String()
			checkKeys(body)
			if !strings.Contains(body, "Could not load choices") || strings.Contains(body, "no longer available") {
				t.Error("earlier read failure was not reported as a temporary failure")
			}
			body = post(t, s, path, values, unlocked()).Body.String()
			checkKeys(body)
			if strings.Contains(body, "Could not load choices") {
				t.Fatal("failure persisted after recovery")
			}

			carryDisplay(body, values)
			fail.Store(true)
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
			}
			checkKeys(w.Body.String())
			if !strings.Contains(w.Body.String(), `id="m-s0_target" tabindex="-1" data-field-error`) {
				t.Error("expected a focusable error when the control is unavailable")
			}
			if !strings.Contains(w.Body.String(), "Could not load choices") || !slices.Equal(up.calls(), []string{"/items", "/items", "/items", "/items"}) {
				t.Errorf("unchecked selection reached submit or was not explained: %v", up.calls())
			}
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if got := up.calls(); len(got) != 6 || !slices.Equal(got[4:], []string{"/items", "/apply/" + strings.Join(tc.keys, "-")}) {
				t.Fatalf("recovered choices were not submitted exactly once: %v", got)
			}
			empty.Store(true)
			body = post(t, s, path, values, unlocked()).Body.String()
			key, ok := hiddenField(body, "s0_target")
			if !ok || key != "" || strings.Contains(body, "_auto_s0_target") || strings.Contains(body, "Could not load choices") {
				t.Error("a successful empty list should clear the selection")
			}
		})
	}
}

func TestOptionFailureAcrossStepBoundary(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
[input]
available={}
[[element]]
type="select"
name="target"
options="{{ available }}"
[[element]]
type="select"
name="unrelated"
options=["a"]
[[element]]
type="select"
name="removed"
options=[]
`
	files["klyfts/flow.toml"] = `
[[request]]
use="read"
[[compute]]
ids="{{ map(items ?? [], .id) }}"
[[step]]
form="pick"
input={available="{{ ids }}"}
[[step]]
[[step.element]]
type="text"
name="notes"
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	fail.Store(true)
	values := url.Values{"_step": {"1"}, "s0_target": {"a"}, "s0_unrelated": {"a"}, "s0_removed": {"a"}}
	body := post(t, s, "/klyfts/flow", values, unlocked()).Body.String()
	for key, want := range map[string]string{"s0_target": "a", "s0_unrelated": "a", "s0_removed": ""} {
		if got, ok := hiddenField(body, key); !ok || got != want {
			t.Errorf("after failure %s=%q, want %q", key, got, want)
		}
	}
}

func TestManualChoiceDoesNotNeedFailedDefault(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
[[request]]
use="read"
[[element]]
type="select"
name="target"
options=["a","b"]
default="{{ items[0].id }}"
[output]
target="{{ target }}"
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	values := url.Values{"s0_target": {"b"}}
	carryDisplay(get(t, s, "/klyfts/flow", unlocked()).Body.String(), values)
	nextStep(t, s, "/klyfts/flow", values, unlocked())
	fail.Store(true)
	w := post(t, s, "/klyfts/flow/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") == "" {
		t.Fatal("an unused default blocked a verified manual choice")
	}
	awaitSubmit(t, s, w)
	if !slices.Equal(up.calls(), []string{"/items", "/items", "/items", "/touch/b"}) {
		t.Errorf("calls %v", up.calls())
	}
}

func TestViewFilterRetainsSelectionDuringOutage(t *testing.T) {
	for _, tc := range []struct {
		kind, extra, url string
		keys             []string
	}{
		{"select", "default='a'", "target=a", []string{"a"}},
		{"multiselect", "", "target=a&target=b", []string{"a", "b"}},
		{"radio", "", "target=b", []string{"b", ""}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			files := fixture()
			files["views/dash.toml"] = `
[[request]]
use="read"
[[compute]]
ids="{{ map(items ?? [], .id) }}"
[[element]]
type="` + tc.kind + `"
name="target"
url=true
options="{{ ids }}"
` + tc.extra
			up, fail, empty := selectionSource(t)
			s := newServer(t, up, files)
			values := url.Values{"filter_target": tc.keys}
			if tc.extra != "" {
				values.Set("_auto_filter_target", "1")
			}
			fail.Store(true)
			const path = "/views/dash"
			w := post(t, s, path, values, unlocked())
			body := w.Body.String()
			if !strings.Contains(body, "Could not load choices") || strings.Contains(body, "no longer available") || w.Header().Get("HX-Replace-Url") != path+"?"+tc.url {
				t.Errorf("failed options read changed selection or reported removal: URL %q", w.Header().Get("HX-Replace-Url"))
			}
			for name, keys := range values {
				for _, key := range keys {
					if key != "" && !strings.Contains(body, `type="hidden" name="`+name+`" value="`+key+`"`) {
						t.Errorf("missing retry field %s=%s", name, key)
					}
				}
			}
			recovered := post(t, s, path, values, unlocked())
			if recovered.Header().Get("HX-Replace-Url") != path+"?"+tc.url || strings.Contains(recovered.Body.String(), "Could not load choices") {
				t.Error("failed to recover")
			}
			empty.Store(true)
			removed := post(t, s, path, values, unlocked())
			if removed.Header().Get("HX-Replace-Url") != path+"?target=" || !strings.Contains(removed.Body.String(), "no longer available") {
				t.Error("a successful empty list must clear the selection")
			}
		})
	}
}

func TestOutageHidesFilterWithoutLosingBookmark(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[request]]
use="read"
[[compute]]
ids="{{ map(items ?? [], .id) }}"
[[element]]
type="radio"
name="target"
url=true
visible="{{ len(ids) > 0 }}"
options="{{ ids }}"
[[widget]]
type="text"
value="Using {{ target ?? 'none' }}"
`
	up, fail, empty := selectionSource(t)
	s := newServer(t, up, files)
	values := url.Values{"filter_target": {"", "b"}}
	const path = "/views/dash"
	fail.Store(true)
	w := post(t, s, path, values, unlocked())
	location := w.Header().Get("HX-Replace-Url")
	if location != path+"?target=b" || !strings.Contains(w.Body.String(), "Using none") {
		t.Errorf("unavailable filter must keep bookmark but contribute no answer, got %q", location)
	}
	if body := get(t, s, location, unlocked()).Body.String(); !strings.Contains(body, "Using b") {
		t.Error("reopening bookmark after recovery lost selection")
	}
	empty.Store(true)
	if got := post(t, s, path, values, unlocked()).Header().Get("HX-Replace-Url"); got != path {
		t.Errorf("ordinary hidden filter must stay out of the URL, got %q", got)
	}
}

func TestPendingFilterDefaultSurvivesBookmark(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[request]]
use="read"
[[element]]
type="select"
name="target"
options="{{ map(items, .id) }}"
default="a"
url=true
[[widget]]
type="text"
value="Using {{ target ?? 'none' }}"
`
	up, _, empty := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	for _, tc := range []struct {
		name, location, result string
		values                 url.Values
	}{
		{"pending", path, "Using a", url.Values{"filter_target": {""}, "_auto_filter_target": {"1"}}},
		{"cleared", path + "?target=", "Using none", url.Values{"filter_target": {""}}},
		{"removed", path + "?target=", "Using none", url.Values{"filter_target": {"a"}, "_auto_filter_target": {"1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			empty.Store(true)
			location := post(t, s, path, tc.values, unlocked()).Header().Get("HX-Replace-Url")
			if location != tc.location {
				t.Errorf("bookmark = %q, want %q", location, tc.location)
			}
			empty.Store(false)
			if !strings.Contains(get(t, s, location, unlocked()).Body.String(), tc.result) {
				t.Errorf("expected %q after reopening bookmark", tc.result)
			}
		})
	}
}

func TestChoiceOutageOverridesFormattedValidation(t *testing.T) {
	const control = `
[[request]]
use="read"
[[element]]
type="multiselect"
name="target"
options="{{ map(items ?? [], .id) }}"
[[element.validate]]
check="{{ len(target) > 0 }}"
message="Pick **one**."
`
	files := fixture()
	files["forms/pick.toml"] = control + `
[output]
target="{{ target }}"
`
	files["views/dash.toml"] = control
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	for _, path := range []string{"/klyfts/flow", "/views/dash"} {
		fail.Store(true)
		body := get(t, s, path, unlocked()).Body.String()
		const validation = "Pick <strong>one</strong>."
		if !strings.Contains(body, "Could not load choices. Try again.") || strings.Contains(body, validation) {
			t.Errorf("%s: validation masked the choice outage", path)
		}
		if !strings.Contains(get(t, s, path, unlocked()).Body.String(), validation) {
			t.Errorf("%s: missing formatted validation after recovery", path)
		}
	}
}
