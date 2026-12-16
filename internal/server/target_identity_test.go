package server

import (
	"net/url"
	"strings"
	"testing"
)

func TestActionRowIdentity(t *testing.T) {
	for _, column := range []struct{ name, config string }{
		{"button", `type="button"`},
		{"menu", `type="actions"
display="menu"
[[widget.column.action]]`},
	} {
		for _, lookup := range []struct {
			name, expr string
			outage     bool
		}{
			{"missing source", `{{ len(items ?? []) > 0 ? 'Production' : 'Staging' }}`, true},
			{"bad label", `Production {{ items[0].id }}`, false},
		} {
			t.Run(column.name+"/"+lookup.name, func(t *testing.T) {
				files := fixture()
				files["views/dash.toml"] = `
[[element]]
name="prefix"
type="text"
default="Deploy"
[[request]]
use="read"
[[widget]]
type="table"
source=["a"]
row_name="{{ prefix }} ` + lookup.expr + `"
[[widget.column]]
` + column.config + `
label="Apply"
request="write"
input={target="{{ row }}"}
[[widget]]
type="button"
label="Independent"
request="write"
input={target="other"}
`
				up, fail, empty := selectionSource(t)
				s := newServer(t, up, files)
				const path = "/views/dash"
				const action = `hx-post="/actions/write?target=a"`
				fail.Store(lookup.outage)
				empty.Store(!lookup.outage)
				body := get(t, s, path, unlocked()).Body.String()
				if strings.Contains(body, action) || strings.Contains(body, "Staging") || !strings.Contains(body, `Action data is unavailable.`) {
					t.Error("a failed row name still identifies an actionable target")
				}
				if !strings.Contains(body, `hx-post="/actions/write?target=other"`) {
					t.Error("unrelated button blocked")
				}
				empty.Store(false)
				body = get(t, s, path, unlocked()).Body.String()
				if !strings.Contains(body, action) || !strings.Contains(body, "Deploy Production") || strings.Count(body, `data-action-filters="filter_prefix"`) != 1 {
					t.Error("the recovered row action must depend on edits to its display name")
				}
			})
		}
	}
}

func TestDirectRunRequiresUsableDisplay(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"unavailable options", `options="{{ map(items, .id) }}"
option_label="Production {{ option }}"`},
		{"unavailable eligibility", `options=["a"]
option_disabled="{{ len(items) == 0 }}"
option_label="Production {{ option }}"`},
		{"unavailable label", `options=["a"]
option_label="Production {{ items[0].id }}"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = `
review=false
[[request]]
use="read"
[[step]]
[[step.element]]
type="select"
name="target"
default="a"
disabled="{{ true }}"
` + tc.source + `
[[submit]]
use="write"
pass=["target"]
`
			up, fail, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			fail.Store(true)
			body := get(t, s, path, unlocked()).Body.String()
			if strings.Contains(body, "Production a") || !strings.Contains(body, "Could not load") {
				t.Fatal("expected an unavailable target")
			}
			values := url.Values{}
			collect := func() {
				carryDisplay(body, values)
				for _, field := range []string{"s0_target", "_auto_s0_target"} {
					if v, ok := hiddenField(body, field); ok {
						values.Set(field, v)
					}
				}
			}
			collect()
			w := post(t, s, path+"/submit", values, unlocked())
			if w.Header().Get("HX-Trigger") != "" {
				awaitSubmit(t, s, w)
				t.Fatalf("unseen target accepted: %v", up.calls())
			}
			body = w.Body.String()
			if !strings.Contains(body, "Production a") || len(up.calls()) != 2 {
				t.Fatal("expected the recovered target before any write")
			}
			collect()
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if calls := up.calls(); len(calls) != 4 || calls[3] != "/touch/a" {
				t.Fatalf("write after seeing recovered target: %v", calls)
			}
		})
	}
}

// The same rule applies to an automatic value when there is no select.
// Both displays have a disabled text field, but only one has the real target.
func TestDirectRecoveryFromFallback(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
review=false
[[request]]
use="read"
[[step]]
[[step.element]]
type="text"
name="target"
default="{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"
disabled="{{ true }}"
[[submit]]
use="write"
pass=["target"]
`
	up, fail, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	fail.Store(true)
	values := url.Values{"s0_target": {"fallback"}, "_auto_s0_target": {"1"}}
	body := get(t, s, path, unlocked()).Body.String()
	carryDisplay(body, values)
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" {
		awaitSubmit(t, s, w)
		t.Fatalf("displayed fallback but submitted %v", up.calls())
	}
	if !strings.Contains(w.Body.String(), `value="a"`) {
		t.Fatal("missing recovered target")
	}
}

// Moving a lookup out of a label into a named compute must not change
// whether a target can be identified.
func TestTargetIdentityThroughCompute(t *testing.T) {
	files := fixture()
	files["views/dash.toml"] = `
[[request]]
use="read"
[[compute]]
project="{{ items[0].id }}"
[[element]]
type="select"
name="target"
options=["a"]
option_label="{{ project ?? 'Staging' }} {{ option }}"
[[widget]]
type="button"
label="Apply"
request="write"
pass=["target"]
`
	up, _, empty := selectionSource(t)
	s := newServer(t, up, files)
	values := url.Values{"filter_target": {"a"}}
	empty.Store(true)
	body := post(t, s, "/views/dash", values, unlocked()).Body.String()
	if strings.Contains(body, "Staging") || strings.Contains(body, `hx-post="/actions/write`) {
		t.Error("failed computation offered a working target under a fallback name")
	}
	empty.Store(false)
	body = post(t, s, "/views/dash", values, unlocked()).Body.String()
	if !strings.Contains(body, `hx-post="/actions/write?target=a"`) {
		t.Error("healthy computation blocked the action")
	}
}
