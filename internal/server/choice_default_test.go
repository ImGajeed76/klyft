package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

// The API suggests a target. It does not supply the list of valid targets.
func suggestionFixture(kind string) map[string]string {
	def, target := "{{ items[0].id }}", "{{ target }}"
	if kind == "multiselect" {
		def, target = "{{ [items[0].id] }}", "{{ join(target ?? [], ',') }}"
	}
	control := `
[[request]]
use="read"
[[element]]
type="` + kind + `"
name="target"
options=["a","b"]
default="` + def + `"
`
	files := fixture()
	files["forms/pick.toml"] = control + `
[output]
target="` + target + `"
`
	files["views/dash.toml"] = control + `
url=true
[[widget]]
type="button"
label="Apply"
request="write"
input={target="` + target + `"}
`
	return files
}

func checkManualOptions(t *testing.T, body, field, kind string) {
	t.Helper()
	if _, ok := hiddenField(body, autoPrefix+field); !ok {
		t.Error("a missing suggestion must still be eligible for retry")
	}
	if kind != "radio" {
		_, rest, found := strings.Cut(body, "<select ")
		attrs, _, _ := strings.Cut(rest, ">")
		if !found || strings.Contains(attrs, " disabled") {
			t.Fatal("the suggested default failed but the valid list is disabled")
		}
	}
	for _, key := range []string{"a", "b"} {
		start := `<option value="` + key + `"`
		if kind == "radio" {
			start = `id="radio-` + field + `-` + key + `"`
		}
		_, rest, found := strings.Cut(body, start)
		attrs, _, _ := strings.Cut(rest, ">")
		if !found || strings.Contains(attrs, "disabled") || strings.Contains(attrs, "selected") || strings.Contains(attrs, "checked") {
			t.Errorf("expected an enabled, unselected option %s", key)
		}
	}
}

// Manual answers must be possible from the first render, even if the
// suggestion never recovers. The mock rejects no requests on our behalf.
func TestEditableChoiceWithFailedDefault(t *testing.T) {
	for _, kind := range []string{"select", "radio", "multiselect"} {
		t.Run(kind, func(t *testing.T) {
			up, _, empty := selectionSource(t)
			empty.Store(true)
			s := newServer(t, up, suggestionFixture(kind))
			const path = "/klyfts/flow"
			body := get(t, s, path, unlocked()).Body.String()
			checkManualOptions(t, body, "s0_target", kind)
			values := url.Values{"s0_target": {""}, "_auto_s0_target": {"1"}}
			carryDisplay(body, values)
			body = nextStep(t, s, path, values, unlocked()).Body.String()
			if values.Has(reviewField) || values.Get(stepField) != "0" {
				t.Fatal("the unresolved suggestion should require a choice")
			}
			checkManualOptions(t, body, "s0_target", kind)
			values.Del("_auto_s0_target")
			values.Set("s0_target", "b")
			body = nextStep(t, s, path, values, unlocked()).Body.String()
			if !values.Has(reviewField) || !strings.Contains(body, ">b</span>") {
				t.Fatal("expected review of manual choice b")
			}
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if got := up.calls(); !slices.Equal(got, []string{"/items", "/items", "/items", "/items", "/touch/b"}) {
				t.Fatalf("unexpected requests %v", got)
			}
		})
	}
}

func TestEditableFilterWithFailedDefault(t *testing.T) {
	for _, kind := range []string{"select", "radio", "multiselect"} {
		t.Run(kind, func(t *testing.T) {
			up, _, empty := selectionSource(t)
			empty.Store(true)
			s := newServer(t, up, suggestionFixture(kind))
			const path = "/views/dash"
			values := url.Values{"filter_target": {""}, "_auto_filter_target": {"1"}}
			w := post(t, s, path, values, unlocked())
			checkManualOptions(t, w.Body.String(), "filter_target", kind)
			if w.Header().Get("HX-Replace-Url") != path || strings.Contains(w.Body.String(), `hx-post="/actions/write`) {
				t.Fatal("unresolved suggestion became a bookmark or action")
			}
			w = post(t, s, path, url.Values{"filter_target": {"b"}}, unlocked())
			if w.Header().Get("HX-Replace-Url") != path+"?target=b" || !strings.Contains(w.Body.String(), `hx-post="/actions/write?target=b"`) {
				t.Fatal("manual choice did not restore the bookmark and action")
			}
			empty.Store(false)
			w = post(t, s, path, values, unlocked())
			if !strings.Contains(w.Body.String(), `hx-post="/actions/write?target=a"`) {
				t.Fatal("an untouched default did not recover")
			}
		})
	}
}

func TestEditableDefaultConfirmationNotice(t *testing.T) {
	files := suggestionFixture("select")
	files["klyfts/flow.toml"] = "review=false\n" + files["klyfts/flow.toml"] + `
[button]
confirm="Apply to {{ target }}?"
`
	up, _, empty := selectionSource(t)
	empty.Store(true)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_target": {""}, "_auto_s0_target": {"1"}}
	checkPending := func(body string) {
		t.Helper()
		carryDisplay(body, values)
		if values.Has(confirmationField) || !strings.Contains(body, "Default unavailable. Choose an option.") {
			t.Fatal("expected a choice before confirmation")
		}
		if strings.Contains(body, "Try again.") {
			t.Error("the retry notice conflicts with the instruction to choose an option")
		}
	}
	checkPending(get(t, s, path, unlocked()).Body.String())
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" {
		t.Fatal("an unresolved suggestion started a run")
	}
	checkPending(w.Body.String())

	values.Del("_auto_s0_target")
	values.Set("s0_target", "b")
	body := post(t, s, path, values, unlocked()).Body.String()
	carryDisplay(body, values)
	if !values.Has(confirmationField) || !strings.Contains(body, "Apply to b?") || strings.Contains(body, "Default unavailable") {
		t.Fatal("expected the manual choice to restore the confirmation")
	}
	awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
	if got := up.calls(); !slices.Equal(got, []string{"/items", "/items", "/items", "/items", "/touch/b"}) {
		t.Fatalf("unexpected requests %v", got)
	}
}

func TestEditableDefaultDirectRun(t *testing.T) {
	files := suggestionFixture("select")
	files["klyfts/flow.toml"] = "review=false\n" + files["klyfts/flow.toml"]
	up, _, empty := selectionSource(t)
	empty.Store(true)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_target": {""}, "_auto_s0_target": {"1"}}
	body := get(t, s, path, unlocked()).Body.String()
	carryDisplay(body, values)
	for _, unavailable := range []bool{true, false} {
		empty.Store(unavailable)
		w := post(t, s, path+"/submit", values, unlocked())
		if w.Header().Get("HX-Trigger") != "" {
			awaitSubmit(t, s, w)
			t.Fatalf("premature write %v", up.calls())
		}
		body = w.Body.String()
		if unavailable && (!strings.Contains(body, "Choose an option.") || strings.Contains(body, "Could not load the form")) {
			t.Error("a usable list should prompt for a choice instead of a reload")
		}
		carryDisplay(body, values)
	}
	if !strings.Contains(body, `value="a" selected`) {
		t.Fatal("expected the restored suggestion before Run")
	}
	values.Set("s0_target", "a")
	awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
	if got := up.calls(); !slices.Equal(got, []string{"/items", "/items", "/items", "/items", "/touch/a"}) {
		t.Fatalf("unexpected requests %v", got)
	}
}

// A suggestion can fail after it has already selected a key. The next
// render must still be able to detect removal, or a new default could
// silently replace it. A deliberate edit takes precedence over that history.
func TestEditableDefaultKeepsRemovalHistory(t *testing.T) {
	files := suggestionFixture("multiselect")
	files["views/dash.toml"] = strings.Replace(files["views/dash.toml"], `options=["a","b"]`, `
options="{{ region == 'east' ? ['a','b'] : ['b'] }}"`, 1)
	files["views/dash.toml"] = `
[[element]]
type="text"
name="region"
default="east"
` + files["views/dash.toml"]
	up, _, empty := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	empty.Store(true)
	values := url.Values{"filter_target": {"a"}, "_auto_filter_target": {"1"}}
	body := post(t, s, path, values, unlocked()).Body.String()
	checkManualOptions(t, body, "filter_target", "multiselect")
	previous, ok := hiddenField(body, "_prior_filter_target")
	if !ok || previous != "a" {
		t.Fatal("missing last displayed key for retry")
	}
	values.Set("_prior_filter_target", previous)
	values.Set("filter_target", "")
	values.Set("filter_region", "west")
	empty.Store(false)
	w := post(t, s, path, values, unlocked())
	if w.Header().Get("HX-Replace-Url") != path+"?target=" || !strings.Contains(w.Body.String(), "no longer available") || strings.Contains(w.Body.String(), "_auto_filter_target") {
		t.Error("a disappeared choice must clear even after a missing suggestion")
	}
	empty.Store(true)
	values.Del("_auto_filter_target")
	values.Set("filter_region", "east")
	values.Add("filter_target", "b")
	w = post(t, s, path, values, unlocked())
	if w.Header().Get("HX-Replace-Url") != path+"?target=b" || !strings.Contains(w.Body.String(), `hx-post="/actions/write?target=b"`) {
		t.Fatal("the previous suggestion affected the edited multiselect")
	}
}
