package server

import (
	"net/url"
	"strings"
	"testing"
)

func TestFailedDefaultCannotRestoreRemovedChoice(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[request]]
use="read"
[[element]]
type="select"
name="region"
options=["east","west"]
default="east"
[[element]]
type="select"
name="target"
url=true
options="{{ region == 'east' ? ['a','b'] : ['b'] }}"
default="{{ items[0].id }}"
[[widget]]
type="text"
value="Using {{ target ?? 'none' }}"
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/views/dash"
	const marker = "_auto_filter_target"
	initial := get(t, s, path, unlocked()).Body.String()
	if !strings.Contains(initial, "Using a") || !strings.Contains(initial, marker) {
		t.Fatal("expected the automatic choice a in east")
	}

	fail.Store(true)
	values := url.Values{"filter_region": {"west"}, "filter_target": {"a"}, marker: {"1"}}
	w := post(t, s, path, values, unlocked())
	body := w.Body.String()
	location := w.Header().Get("HX-Replace-Url")
	if location != path+"?target=" || !strings.Contains(body, "no longer available") || strings.Contains(body, marker) {
		t.Errorf("west removed a, got URL %q and automatic marker %t", location, strings.Contains(body, marker))
	}
	// The bookmark reopens in east, where a is available again.
	if !strings.Contains(get(t, s, location, unlocked()).Body.String(), "Using none") {
		t.Error("reopening the bookmark after recovery restored the removed choice")
	}
}

func TestOutageHidingParentPreservesChildForRetry(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
[[request]]
use="read"
[[element]]
type="select"
name="parent"
visible="{{ len(items ?? []) > 0 }}"
options="{{ items }}"
option_key="{{ option.id }}"
[[element]]
type="select"
name="child"
options="{{ parent?.id == 'a' ? ['x','y'] : [] }}"
[output]
chosen="{{ child }}"
`
	files["klyfts/flow.toml"] = `
review=false
[[step]]
form="pick"
[[step]]
[[step.element]]
type="text"
name="notes"
help="Using {{ chosen ?? 'none' }}"
[[submit]]
use="write"
input={target="{{ chosen }}"}
`
	up, fail, empty := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"_step": {"0", "1"}, "s0_parent": {"a"}, "s0_child": {"y"}}
	if !strings.Contains(post(t, s, path, values, unlocked()).Body.String(), "Using y") {
		t.Fatal("expected the selected child on step two")
	}

	fail.Store(true)
	values.Set("_step", "1")
	values.Set("s1_notes", "edited")
	body := post(t, s, path, values, unlocked()).Body.String()
	if !strings.Contains(body, "Could not load choices") || !strings.Contains(body, "Using none") {
		t.Error("the child must be unavailable to later expressions during the outage")
	}
	for field, want := range map[string]string{"s0_parent": "a", "s0_child": "y"} {
		got, ok := hiddenField(body, field)
		if !ok || got != want {
			t.Errorf("retry field %s=%q, want %q", field, got, want)
		}
		values.Set(field, got)
	}
	if !strings.Contains(post(t, s, path, values, unlocked()).Body.String(), "Using y") {
		t.Error("lost child after recovery")
	}

	empty.Store(true)
	body = post(t, s, path, values, unlocked()).Body.String()
	if got, ok := hiddenField(body, "s0_child"); !ok || got != "" || strings.Contains(body, "Could not load choices") {
		t.Error("a successful empty list hiding the parent must clear the child")
	}
}
