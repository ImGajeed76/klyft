package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestHiddenStepChoiceRecovery(t *testing.T) {
	for _, tc := range []struct{ name, step string }{
		{"element", `
[[step.element]]
name = "parent"
type = "select"
options = "{{ map(items, .id) }}"
`},
		{"compute", `
[[step.compute]]
parent = "{{ items[0].id }}"
`},
		{"request", `
[[step.request]]
[step.request.send]
path = "/parent"
[step.request.output]
parent = "{{ response.data[0].id }}"
`},
		{"standalone", `form = "pick"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["forms/pick.toml"] = `
[[element]]
name = "input_key"
type = "select"
options = ["a","b"]
[output]
parent = "{{ input_key }}"
`
			files["klyfts/flow.toml"] = `
review = false
[[request]]
use = "read"
[[step]]
visible = "{{ len(items ?? []) > 0 }}"
` + tc.step + `
[[step]]
[[step.element]]
name = "child"
type = "select"
options = "{{ parent == 'a' ? ['x','y'] : [] }}"
[[step]]
[[step.element]]
name = "notes"
type = "text"
help = "Using {{ child ?? 'none' }}"
[[submit]]
use = "write"
input = {target = "{{ child ?? 'fallback' }}"}
`
			up, fail, empty := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"_step": {"1", "2"}, "s1_child": {"y"}}
			switch tc.name {
			case "element":
				values.Set("s0_parent", "a")
			case "standalone":
				values.Set("s0_input_key", "a")
			}
			if !strings.Contains(post(t, s, path, values, unlocked()).Body.String(), "Using y") {
				t.Fatal("expected the selected child on the final step")
			}

			values.Set("_step", "2")
			values.Set("s2_notes", "edited")
			fail.Store(true)
			body := post(t, s, path, values, unlocked()).Body.String()
			key, ok := hiddenField(body, "s1_child")
			if !ok || key != "y" || !strings.Contains(body, "Using none") {
				t.Errorf("unavailable child must be kept only for retry, got %q", key)
			}
			values.Set("s1_child", key)
			before := len(up.calls())
			fail.Store(true)
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
				t.Errorf("an unavailable choice started a run: %v", up.calls())
			}
			if got := up.calls()[before:]; !slices.Equal(got, []string{"/items"}) {
				t.Errorf("unexpected calls while the parent was unavailable: %v", got)
			}
			if !strings.Contains(post(t, s, path, values, unlocked()).Body.String(), "Using y") {
				t.Error("retry lost the child after recovery")
			}
			empty.Store(true)
			body = post(t, s, path, values, unlocked()).Body.String()
			if got, ok := hiddenField(body, "s1_child"); !ok || got != "" || strings.Contains(body, "Could not load choices") {
				t.Error("healthy empty response should clear the child")
			}
		})
	}
}

func TestInvalidChoiceListRecovery(t *testing.T) {
	for _, tc := range []struct{ name, options, extra string }{
		{"duplicate", "['a','b','b']", ""},
		{"empty key", "['a','']", ""},
		{"wrong shape", "'invalid'", ""},
		{"expression error", "items[0].choices", ""},
		{"disabled check error", "['a','b']", `option_disabled = "{{ items[0].disabled }}"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			const read = `
[[request]]
use = "read"
[[element]]
name = "target"
type = "select"
default = "a"
`
			options := `
options = "{{ len(items) == 0 ? ` + tc.options + ` : map(items, .id) }}"
` + tc.extra + `
[[element]]
name = "dependent"
type = "select"
options = "{{ target == 'a' ? ['x','y'] : [] }}"
`
			files["forms/pick.toml"] = `export = ["target", "dependent"]` + read + options
			files["klyfts/flow.toml"] = `
review = false
[[step]]
form = "pick"
[[step]]
[[step.element]]
name = "notes"
type = "text"
help = "Using {{ target ?? 'none' }}/{{ dependent ?? 'none' }}"
[[submit]]
use = "write"
input = {target = "{{ target ?? 'fallback' }}"}
`
			files["views/dash.toml"] = read + "url = true\n" + options + `
[[widget]]
type = "text"
value = "Using {{ target ?? 'none' }}/{{ dependent ?? 'none' }}"
`
			up, _, empty := selectionSource(t)
			s := newServer(t, up, files)
			for _, screen := range []struct{ path, prefix string }{
				{"/klyfts/flow", "s0_"},
				{"/views/dash", "filter_"},
			} {
				target := screen.prefix + "target"
				dependent := screen.prefix + "dependent"
				values := url.Values{target: {"a"}, "_auto_" + target: {"1"}, dependent: {"y"}}
				form := screen.path == "/klyfts/flow"
				if form {
					values.Set("_step", "1")
				}
				empty.Store(true)
				w := post(t, s, screen.path, values, unlocked())
				if !strings.Contains(w.Body.String(), "Using none/none") {
					t.Errorf("%s exposed an unverified answer", screen.path)
				}
				if !form && w.Header().Get("HX-Replace-Url") != screen.path+"?target=a" {
					t.Errorf("lost bookmark: %q", w.Header().Get("HX-Replace-Url"))
				}
				for _, field := range []string{target, "_auto_" + target, dependent} {
					got, ok := hiddenField(w.Body.String(), field)
					if !ok || got != values.Get(field) {
						t.Errorf("lost retry field %s, got %q", field, got)
					}
					values.Set(field, got)
				}
				if form {
					blocked := post(t, s, screen.path+"/submit", values, unlocked())
					if blocked.Header().Get("HX-Trigger") != "" {
						awaitSubmit(t, s, blocked)
						t.Errorf("invalid choices started a run: %v", up.calls())
					}
					if key, ok := hiddenField(blocked.Body.String(), target); !ok || key != "a" {
						t.Error("submit lost the retry key")
					}
				}
				empty.Store(false)
				if !strings.Contains(post(t, s, screen.path, values, unlocked()).Body.String(), "Using a/y") {
					t.Errorf("%s lost verified choices on recovery", screen.path)
				}
			}
		})
	}
}
