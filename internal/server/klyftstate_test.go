package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func hiddenField(body, name string) (string, bool) {
	_, tail, found := strings.Cut(body, `type="hidden" name="`+name+`" value="`)
	value, _, _ := strings.Cut(tail, `"`)
	return value, found
}

func TestSubmitRequiresCurrentConfirmation(t *testing.T) {
	up := newUpstream(t)
	files := fixture()
	files["klyfts/flow.toml"] = `
review = false
[[step]]
form = "pick"
[button]
confirm = "Apply to {{ target }}?"
[[submit]]
use = "write"
pass = ["target"]
`
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_target": {"alpha"}}
	body := post(t, s, path, values, unlocked()).Body.String()
	if !strings.Contains(body, `id="submit-question">Apply to alpha?</p>`) {
		t.Fatal("missing initial confirmation")
	}
	// The browser posts the edited field before the debounced redraw arrives.
	values.Set("s0_target", "beta")
	carryDisplay(body, values)
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" {
		awaitSubmit(t, s, w)
		t.Fatalf("stale confirmation started a run: %v", up.calls())
	}
	body = w.Body.String()
	if !strings.Contains(body, `id="submit-question">Apply to beta?</p>`) || !strings.Contains(body, `value="beta"`) || len(up.calls()) != 0 {
		t.Fatal("expected updated prompt and current form before sending")
	}
	current, ok := hiddenField(body, "_confirmed")
	if !ok {
		t.Fatal("updated form cannot confirm")
	}
	values.Set("_confirmed", current)
	awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
	if got := up.calls(); !slices.Equal(got, []string{"/touch/beta"}) {
		t.Fatalf("confirmed calls %v", got)
	}
}

func TestSubmitRequiresCurrentLinkLabelAndDestination(t *testing.T) {
	up := newUpstream(t)
	files := fixture()
	files["klyfts/flow.toml"] = `
review = false
[[step]]
[[step.element]]
type = "text"
name = "label"
[[step.element]]
type = "text"
name = "href"
[button]
confirm = "Apply [{{ label }}]({{ href }})?"
[[submit]]
use = "write"
input = {target="beta"}
`
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_label": {"Guide"}, "s0_href": {"/one](/two"}}
	body := post(t, s, path, values, unlocked()).Body.String()
	_, ok := hiddenField(body, "_confirmed")
	if !ok || !strings.Contains(body, ">Guide</a>") {
		t.Fatal("missing initial confirmation link")
	}
	// Both prompts flatten to "Apply [Guide](/one](/two)?". Their links differ.
	carryDisplay(body, values)
	values.Set("s0_label", "Guide](/one")
	values.Set("s0_href", "/two")
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" {
		awaitSubmit(t, s, w)
		t.Fatalf("changed link started a run: %v", up.calls())
	}
	body = w.Body.String()
	current, ok := hiddenField(body, "_confirmed")
	if !ok || len(up.calls()) != 0 || !strings.Contains(body, `href="/two">Guide](/one</a>`) {
		t.Fatal("expected the changed link to be shown before any write")
	}
	values.Set("_confirmed", current)
	awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
	if got := up.calls(); !slices.Equal(got, []string{"/touch/beta"}) {
		t.Fatalf("confirmed calls %v", got)
	}
}

func TestFinalConfirmationReadsPastHiddenStep(t *testing.T) {
	up := newUpstream(t)
	files := fixture()
	files["klyfts/flow.toml"] = `
review = false
[[step]]
form = "pick"
[[step]]
form = "pick"
visible = "{{ false }}"
[[request]]
use = "read"
[[compute]]
summary = "{{ items[0].id }}"
[button]
confirm = "Apply to {{ summary }}?"
[[submit]]
use = "write"
input = {target="{{ summary }}"}
`
	s := newServer(t, up, files)
	body := get(t, s, "/klyfts/flow", unlocked()).Body.String()
	if !strings.Contains(body, `id="submit-question">Apply to a?</p>`) || !slices.Equal(up.calls(), []string{"/items"}) {
		t.Fatalf("confirmation missing data, calls %v", up.calls())
	}
}

func TestClearedSelectionStaysClearedOnLaterStep(t *testing.T) {
	for _, request := range []string{"", "[[step.request]]\nuse='read'"} {
		files := fixture()
		files["klyfts/flow.toml"] = `
[input]
available = {}
[[step]]
` + request + `
[[step.element]]
name="target"
type="select"
default="{{ available == 'yes' ? 'blue' : 'red' }}"
options="{{ available == 'yes' ? ['red','blue'] : ['red'] }}"
[[step.element]]
name="remember"
type="text"
visible="{{ false }}"
[[step]]
[[step.element]]
name="echo"
type="text"
default="{{ target }}"
`
		s := newServer(t, newUpstream(t), files)
		values := url.Values{"_step": {"1"}, "_input_available": {"no"}, "s0_target": {"blue"}, "_auto_s0_target": {"1"}, "s0_remember": {"value"}}
		postStep := func() string { return post(t, s, "/klyfts/flow", values, unlocked()).Body.String() }
		body := postStep()
		key, ok := hiddenField(body, "s0_target")
		if !ok || key != "" || strings.Contains(body, "_auto_s0_target") {
			t.Errorf("cleared key %q, present=%v, request=%q", key, ok, request)
		}
		if kept, _ := hiddenField(body, "s0_remember"); kept != "value" {
			t.Error("hidden field lost its answer")
		}
		values.Set("s0_target", key)
		values.Del("_auto_s0_target")
		values.Set("_input_available", "yes")
		body = postStep()
		if strings.Contains(body, `value="blue"`) || strings.Contains(body, `value="red"`) {
			t.Error("selection returned after options recovered")
		}
	}
}

func TestUntouchedDefaultWaitsForOptions(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
[[step]]
[[step.element]]
name="project"
type="text"
[[step.element]]
name="environment"
type="select"
options="{{ project == 'loaded' ? ['dev','prod'] : [] }}"
default="prod"
`
	s := newServer(t, newUpstream(t), files)
	const path = "/klyfts/flow"
	body := get(t, s, path, unlocked()).Body.String()
	values := url.Values{"s0_environment": {""}, "_auto_s0_environment": {"1"}}
	for range 2 {
		if strings.Contains(body, "no longer available") || !strings.Contains(body, "_auto_s0_environment") {
			t.Error("unloaded default was treated as a stale selection")
		}
		body = post(t, s, path, values, unlocked()).Body.String()
	}
	values.Set("s0_project", "loaded")
	if !strings.Contains(post(t, s, path, values, unlocked()).Body.String(), `value="prod" selected`) {
		t.Error("default not selected when available")
	}
	values.Del("_auto_s0_environment")
	if strings.Contains(post(t, s, path, values, unlocked()).Body.String(), `value="prod" selected`) {
		t.Error("manual clear refilled")
	}
}

func TestInvalidStepStopsDownstreamFetches(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
[[step]]
form="pick"
[[request]]
use="read"
[[step]]
[[step.request]]
use="read"
[[step.element]]
name="other"
type="text"
[[submit]]
use="write"
pass=["target"]
`
	for _, path := range []string{"/klyfts/flow", "/klyfts/flow/submit"} {
		up := newUpstream(t)
		s := newServer(t, up, files)
		body := post(t, s, path, url.Values{"_step": {"0", "1"}, "s0_target": {""}}, unlocked()).Body.String()
		if !strings.Contains(body, "Target is required.") || !strings.Contains(body, ">Next<") || len(up.calls()) != 0 {
			t.Errorf("%s after invalid step, expected error and Next without later reads, calls %v", path, up.calls())
		}
	}
}

// A changed form cannot make an expression-based confirmation disappear
// (confirmText falls back to its source), but a config reload can.
func TestRemovedConfirmationRequiresNewClick(t *testing.T) {
	up := newUpstream(t)
	files := fixture()
	const flow = `
review = false
[[step]]
form = "pick"
visible = "{{ false }}"
[[submit]]
use = "write"
input = {target="beta"}
`
	files["klyfts/flow.toml"] = flow + `
[button]
confirm = "Apply to alpha?"
`
	const path = "/klyfts/flow"
	s := newServer(t, up, files)
	empty := url.Values{}
	// Even a direct post with no reachable step can display a fresh prompt.
	first := post(t, s, path+"/submit", empty, unlocked())
	confirmed, ok := hiddenField(first.Body.String(), "_confirmed")
	if !ok || first.Header().Get("HX-Trigger") != "" {
		t.Fatal("missing confirmation should redisplay the final button")
	}
	files["klyfts/flow.toml"] = flow
	s = newServer(t, up, files)
	next := post(t, s, path+"/submit", url.Values{"_confirmed": {confirmed}}, unlocked())
	if next.Header().Get("HX-Trigger") != "" {
		awaitSubmit(t, s, next)
		t.Fatalf("stale prompt survived removal: %v", up.calls())
	}
	if strings.Contains(next.Body.String(), "_confirmed") || !strings.Contains(next.Body.String(), path+"/submit") {
		t.Fatal("removed confirmation left stale state or a dead end")
	}
	carryDisplay(next.Body.String(), empty)
	awaitSubmit(t, s, post(t, s, path+"/submit", empty, unlocked()))
	if !slices.Equal(up.calls(), []string{"/touch/beta"}) {
		t.Fatal("a fresh click without a prompt should submit once")
	}
}

func TestChangingRegionCannotReplaceADisappearedDefault(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
[[step]]
[[step.element]]
name="region"
type="select"
options=["east","west"]
default="east"
[[step.element]]
name="environment"
type="select"
options="{{ region == 'east' ? ['dev','prod'] : ['stage','qa'] }}"
default="{{ region == 'east' ? 'dev' : 'stage' }}"
`
	s := newServer(t, newUpstream(t), files)
	const path = "/klyfts/flow"
	initial := get(t, s, path, unlocked()).Body.String()
	if !strings.Contains(initial, `value="dev" selected`) || !strings.Contains(initial, "_auto_s0_environment") {
		t.Fatal("initial automatic selection missing")
	}
	values := url.Values{"s0_region": {"west"}, "s0_environment": {"dev"}, "_auto_s0_environment": {"1"}}
	for range 2 {
		body := post(t, s, path, values, unlocked()).Body.String()
		if !strings.Contains(body, `value="stage"`) || strings.Contains(body, `value="stage" selected`) || strings.Contains(body, "_auto_s0_environment") {
			t.Fatal("region change silently selected a replacement environment")
		}
		values.Del("_auto_s0_environment")
		values.Set("s0_environment", "")
	}
}
