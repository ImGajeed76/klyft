package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestDecisionRequiresReliableFacts(t *testing.T) {
	for _, tc := range []struct{ name, setting string }{
		{"confirm", "review=false\n[button]\nconfirm=\"Restart {{ affected }} hosts?\""},
		{"review", "[review]\nImpact=\"Restart {{ affected }} hosts?\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = tc.setting + `
[[request]]
use="read"
[[compute]]
affected="{{ len(items ?? []) }}"
[[step]]
[[step.element]]
name="note"
type="text"
default="prod"
[[submit]]
use="write"
input={target="{{ note }}"}
`
			up, fail, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"s0_note": {"prod"}}
			fail.Store(true)
			body := get(t, s, path, unlocked()).Body.String()
			carryDisplay(body, values)
			if tc.name == "confirm" && !strings.Contains(body, "Could not load the information for this action. Try again.") {
				t.Error("missing retry notice for a confirmation the operator cannot resolve by editing a field")
			}
			if tc.name == "review" {
				fail.Store(true)
				review := nextStep(t, s, path, values, unlocked()).Body.String()
				if !strings.Contains(review, `role="alert" tabindex="-1"`) || !strings.Contains(review, "Unavailable") {
					t.Fatal("Next must present a focusable notice for unavailable review facts")
				}
			}
			for _, offline := range []bool{true, true, false} {
				fail.Store(offline)
				w := post(t, s, path+"/submit", values, unlocked())
				if w.Header().Get("HX-Trigger") != "" {
					awaitSubmit(t, s, w)
					t.Fatalf("submitted before user saw reliable information: %v", up.calls())
				}
				body := w.Body.String()
				if offline && (!strings.Contains(body, "Could not load the form") || strings.Contains(body, "Restart 0 hosts?")) {
					t.Fatal("expected an outage notice without misleading fallback text")
				}
				if !offline && !strings.Contains(body, "Restart 2 hosts?") {
					t.Fatal("expected corrected information before Run")
				}
				carryDisplay(body, values)
			}
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if got := up.calls(); got[len(got)-1] != "/touch/prod" {
				t.Fatalf("recovery: %v", got)
			}
		})
	}
}

func TestZeroStepReviewAfterReload(t *testing.T) {
	files := fixture()
	const submit = `
[[submit]]
use="write"
pass=["target"]
`
	files["klyfts/flow.toml"] = "review=false\n[[step]]\nform='pick'" + submit
	up := newUpstream(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_target": {"alpha"}}
	carryDisplay(post(t, s, path, values, unlocked()).Body.String(), values)
	reloadFlow(t, s, "review=false\n[constants]\ntarget='beta'"+submit)
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" {
		awaitSubmit(t, s, w)
		t.Fatalf("ran before replacement review: %v", up.calls())
	}
	carryDisplay(w.Body.String(), values)
	if !values.Has(reviewField) || len(up.calls()) != 0 {
		t.Fatal("expected review before writes")
	}
	awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
	if !slices.Equal(up.calls(), []string{"/touch/beta"}) {
		t.Fatalf("writes after review: %v", up.calls())
	}
}

func TestGeneratedReviewRequiresReliableFacts(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"automatic", `
[[step]]
[[step.element]]
name="target"
type="text"
default="{{ len(items ?? []) > 0 ? items[0].id : 'fallback' }}"`},
		{"visibility", `
[[step]]
visible="{{ len(items ?? []) != 1 }}"
[[step.element]]
name="target"
type="text"
default="a"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fixture()
			files["klyfts/flow.toml"] = `
[[request]]
use="read"
` + tc.source + `
[[submit]]
use="write"
pass=["target"]
`
			up, fail, _ := selectionSource(t)
			s := newServer(t, up, files)
			const path = "/klyfts/flow"
			values := url.Values{"s0_target": {"fallback"}, "_auto_s0_target": {"1"}}
			fail.Store(true)
			carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
			fail.Store(true)
			body := nextStep(t, s, path, values, unlocked()).Body.String()
			for _, offline := range []bool{true, false} {
				if values.Has(reviewField) || !strings.Contains(body, "Unavailable") || !strings.Contains(body, `role="alert"`) {
					t.Error("expected unavailable row, notice and no approval")
				}
				fail.Store(offline)
				w := post(t, s, path+"/submit", values, unlocked())
				if w.Header().Get("HX-Trigger") != "" {
					awaitSubmit(t, s, w)
					t.Fatalf("wrote before recovered review: %v", up.calls())
				}
				body = w.Body.String()
				carryDisplay(body, values)
			}
			if !values.Has(reviewField) || !strings.Contains(body, ">a</span>") {
				t.Fatal("missing recovered target or approval")
			}
			awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
			if got := up.calls(); !slices.Equal(got, []string{"/items", "/items", "/items", "/items", "/items", "/touch/a"}) {
				t.Fatalf("expected a single approved write, got %v", got)
			}
		})
	}
}

func TestChangedStepDoesNotReportLookaheadOutage(t *testing.T) {
	const source = `
[[step]]
[[step.element]]
name="note"
type="text"
default="prod"
`
	const rest = `
[[step]]
[[step.request]]
use="read"
[[step.element]]
name="target"
type="select"
options="{{ map(items, .id) }}"
[[submit]]
use="write"
input={target="{{ target ?? note }}"}
`
	files := fixture()
	files["klyfts/flow.toml"] = source + rest
	up, _, _ := selectionSource(t)
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	values := url.Values{"s0_note": {"prod"}}
	carryDisplay(get(t, s, path, unlocked()).Body.String(), values)
	nextStep(t, s, path, values, unlocked())
	values.Set("s1_target", "a")
	nextStep(t, s, path, values, unlocked())
	if !values.Has(reviewField) {
		t.Fatal("expected review")
	}
	reloadFlow(t, s, source+`
[[step.element]]
name="extra"
type="text"
default="ok"
`+rest)
	before := len(up.calls())
	w := post(t, s, path+"/submit", values, unlocked())
	if got := up.calls()[before:]; len(got) != 0 || w.Header().Get("HX-Trigger") != "" {
		t.Fatalf("unexpected calls after changed field: %v", got)
	}
	body := w.Body.String()
	if !strings.Contains(body, "Review the updated form") || strings.Contains(body, "Could not load the form") || !strings.Contains(body, `name="s0_extra"`) {
		t.Fatalf("expected updated form notice, outage=%t", strings.Contains(body, "Could not load the form"))
	}
}
