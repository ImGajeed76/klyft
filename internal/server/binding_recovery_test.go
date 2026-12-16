package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

// Each attempt starts with the healthy form. A dependency on a failed
// read must stop even the first write. An independent value can be used
// immediately, without waiting for the unrelated read to recover.
func checkBindingWrites(t *testing.T, files map[string]string, values url.Values, independent bool, want ...string) {
	t.Helper()
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
	before := len(up.calls())
	fail.Store(true)
	w := post(t, s, path+"/submit", values, unlocked())
	if !independent {
		if w.Header().Get("HX-Trigger") != "" {
			awaitSubmit(t, s, w)
			t.Fatalf("ran during outage: %v", up.calls()[before:])
		}
		if got := up.calls()[before:]; !slices.Equal(got, []string{"/items"}) || !strings.Contains(w.Body.String(), "Could not load the form") {
			t.Fatalf("expected only a failed read and an outage notice, saw %v", got)
		}
		carryDisplay(w.Body.String(), values)
		before = len(up.calls())
		w = post(t, s, path+"/submit", values, unlocked())
	}
	awaitSubmit(t, s, w)
	if got, expected := up.calls()[before:], append([]string{"/items"}, want...); !slices.Equal(got, expected) {
		t.Fatalf("got %v, want %v", got, expected)
	}
}

func TestBindingInlineSubmitOutputs(t *testing.T) {
	for _, tc := range []struct {
		name, output, want string
		independent        bool
	}{
		{"derived", "dest", "/touch/a", false},
		{"independent", "other", "/touch/b", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[submit]]
[submit.send]
method="POST"
path="/touch/first"
[submit.output]
dest="{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"
other="{{ response.data[1].id }}"
[[submit]]
use="write"
input={target="{{ ` + tc.output + ` }}"}
`
			checkBindingWrites(t, files, url.Values{}, tc.independent, "/touch/first", tc.want)
		})
	}
}

func TestBindingStepInputSource(t *testing.T) {
	for _, tc := range []struct {
		name, wire, env, want string
		independent           bool
	}{
		{"empty", `, target=""`, "", "/touch/a", false},
		{"whitespace", `, target="  "`, "", "/touch/a", false},
		{"omitted", "", "", "/touch/a", false},
		{"environment", "", `env="KLYFT_TEST_BINDING_TARGET", `, "/touch/env", true},
		{"explicit", `, target="manual"`, `env="KLYFT_TEST_BINDING_TARGET", `, "/touch/manual", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KLYFT_TEST_BINDING_TARGET", "env")
			files := fixture()
			files["forms/pick.toml"] = `
export=["target"]
[input]
source={}
target={ ` + tc.env + `default="{{ len(source ?? []) > 0 ? source[0].id : 'fallback' }}" }
`
			files["klyfts/flow.toml"] = `
review=false
[[request]]
use="read"
[[step]]
form="pick"
input={source="{{ items }}"` + tc.wire + `}
[[submit]]
use="write"
pass=["target"]
`
			checkBindingWrites(t, files, url.Values{}, tc.independent, tc.want)
		})
	}
}

func TestBindingFormExportReplacesOnlyOnSuccess(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
[[element]]
type="select"
name="override"
options=[{id="b"}]
option_key="{{ option.id }}"
[output]
target="{{ override.id }}"
`
	files["klyfts/flow.toml"] = `
review=false
[[request]]
use="read"
[[compute]]
target="{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"
[[step]]
form="pick"
[[submit]]
use="write"
pass=["target"]
`
	t.Run("blank", func(t *testing.T) {
		checkBindingWrites(t, files, url.Values{"s0_override": {""}}, false, "/touch/a")
	})
	t.Run("override", func(t *testing.T) {
		checkBindingWrites(t, files, url.Values{"s0_override": {"b"}}, true, "/touch/b")
	})
}

func TestBindingNewlyVisibleStepKeepsChoice(t *testing.T) {
	for _, tc := range []struct{ name, step string }{
		{"inline", `[[step.compute]]
parent="a"`},
		{"standalone", `form="pick"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["forms/pick.toml"] = `
[output]
parent="{{ 'a' }}"
`
			files["klyfts/flow.toml"] = `
review=false
[[request]]
use="read"
[[step]]
visible="{{ len(items ?? []) == 0 }}"
` + tc.step + `
[[step]]
[[step.element]]
name="child"
type="select"
options="{{ parent == 'a' ? [] : ['x','y'] }}"
[[step]]
[[step.element]]
name="notes"
type="text"
help="Using {{ child ?? 'none' }}"
[[submit]]
use="write"
input={target="{{ child ?? 'fallback' }}"}
`
			up, fail, empty := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"_step": {"1", "2"}, "s1_child": {"y"}}
			redraw := func() string { return post(t, s, path, values, unlocked()).Body.String() }
			if !strings.Contains(redraw(), "Using y") {
				t.Fatal("expected selected child on Notes")
			}
			values.Set("_step", "2")
			values.Set("s2_notes", "edited")
			fail.Store(true)
			body := redraw()
			key, ok := hiddenField(body, "s1_child")
			if !ok || key != "y" || !strings.Contains(body, "Using none") {
				t.Errorf("outage should keep y for retry only, got %q", key)
			}
			values.Set("s1_child", key)
			if !strings.Contains(redraw(), "Using y") {
				t.Error("lost child after recovery")
			}
			empty.Store(true)
			body = redraw()
			if key, ok := hiddenField(body, "s1_child"); !ok || key != "" || strings.Contains(body, "Could not load choices") {
				t.Error("verified empty result should clear child")
			}
		})
	}
}

func TestDisabledSubmitCannotPublishUnavailableOutput(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[step.compute]]
dest="manual"
[[submit]]
disabled="{{ true }}"
[submit.send]
method="POST"
path="/touch/first"
[submit.output]
dest="{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"
[[submit]]
use="write"
input={target="{{ dest }}"}
`
	checkBindingWrites(t, files, url.Values{}, true, "/touch/manual")
}

func TestEarlierResponseCanEnableSubmit(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
review=false
[[step]]
[[step.request]]
use="read"
[[step.compute]]
skip=true
[[submit]]
[submit.send]
method="POST"
path="/touch/first"
[submit.output]
skip="{{ len(response.data) == 0 }}"
[[submit]]
disabled="{{ skip }}"
use="write"
input={target="{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"}
`
	// Before the first write, skip is true. Its response will change
	// that, so a failed target must still block the entire chain.
	checkBindingWrites(t, files, url.Values{}, false, "/touch/first", "/touch/a")
}
