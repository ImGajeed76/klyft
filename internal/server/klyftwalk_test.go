package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestSubmitShowsNewlyReachableStep(t *testing.T) {
	up := newUpstream(t)
	files := fixture()
	files["klyfts/flow.toml"] = `
review = false
[[step]]
[[step.element]]
name = "mode"
type = "text"
[[step]]
visible = "{{ mode == 'advanced' }}"
[[step.element]]
name = "target"
type = "select"
options = ["blue", "green"]
default = "blue"
required = true
[button]
confirm = "Apply **changes**?"
[[submit]]
use = "write"
input = {target = "{{ target ?? 'basic' }}"}
`
	s := newServer(t, up, files)
	const path = "/klyfts/flow"
	body := get(t, s, path, unlocked()).Body.String()
	prompt, ok := hiddenField(body, "_confirmed")
	if !ok || !strings.Contains(body, path+"/submit") {
		t.Fatal("expected a confirmed Run button with the second step hidden")
	}

	// Confirm before the pending redraw replaces Run with Next.
	values := url.Values{"s0_mode": {"advanced"}}
	carryDisplay(body, values)
	w := post(t, s, path+"/submit", values, unlocked())
	if w.Header().Get("HX-Trigger") != "" {
		awaitSubmit(t, s, w)
		t.Fatalf("submitted an unseen default: %v", up.calls())
	}
	body = w.Body.String()
	if len(up.calls()) != 0 || !strings.Contains(body, `name="_step" value="1"`) ||
		!strings.Contains(body, `name="s1_target"`) || !strings.Contains(body, `value="blue" selected`) {
		t.Fatalf("expected the new target choice before any write, calls %v", up.calls())
	}
	if current, ok := hiddenField(body, "_confirmed"); !ok || current != prompt {
		t.Fatal("expected the same confirmation on the new step")
	}
	carryDisplay(body, values)
	values.Set("s1_target", "green")
	awaitSubmit(t, s, post(t, s, path+"/submit", values, unlocked()))
	if got := up.calls(); !slices.Equal(got, []string{"/touch/green"}) {
		t.Errorf("expected only the chosen target, got %v", got)
	}
}

func TestBackPastHiddenStepReadsOptionsOnce(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
export = ["target"]
[[request]]
use = "read"
[[element]]
name = "target"
type = "select"
options = "{{ map(items, .id) }}"
`
	files["klyfts/flow.toml"] = `
[[step]]
form = "pick"
[[step]]
form = "pick"
visible = "{{ false }}"
`
	up := newUpstream(t)
	s := newServer(t, up, files)
	values := url.Values{"_step": {"2", "1"}, "s0_target": {"a"}}
	body := post(t, s, "/klyfts/flow", values, unlocked()).Body.String()
	if !strings.Contains(body, `name="_step" value="0"`) || !strings.Contains(body, `value="a" selected`) {
		t.Error("Back from review did not show the earlier selection")
	}
	if got := up.calls(); !slices.Equal(got, []string{"/items"}) {
		t.Errorf("Back made %v calls, want one fresh /items read", got)
	}
}

func TestBackPastHiddenStepLoadsDisplayOnlyRequests(t *testing.T) {
	files := fixture()
	files["forms/help.toml"] = `
[[request]]
use = "read"
[[element]]
name = "note"
type = "text"
help = "First item: {{ items[0].id }}"
`
	files["klyfts/flow.toml"] = `
[[step]]
form = "help"
[[step]]
form = "pick"
visible = "{{ false }}"
[[step]]
form = "help"
`
	up := newUpstream(t)
	s := newServer(t, up, files)
	values := url.Values{"_step": {"2", "1"}, "s0_note": {"first"}, "s2_note": {"last"}}
	body := post(t, s, "/klyfts/flow", values, unlocked()).Body.String()
	if !strings.Contains(body, `name="_step" value="0"`) || !strings.Contains(body, "First item: a") {
		t.Error("Back did not load help for the preceding step")
	}
	if got := up.calls(); !slices.Equal(got, []string{"/items"}) {
		t.Errorf("expected one read for the displayed step, got %v", got)
	}
}

func TestUpcomingStepVisibilityUsesRememberedAnswers(t *testing.T) {
	files := fixture()
	files["klyfts/flow.toml"] = `
[[step]]
title="Start"
form="pick"
[[step]]
title="Options"
[[step.request]]
use="read"
[[step.element]]
name="mode"
type="text"
[[compute]]
advanced="{{ mode == 'advanced' }}"
[[step]]
title="Advanced settings"
form="pick"
visible="{{ advanced }}"
[[submit]]
use="write"
input={target="{{ mode }}"}
`
	up := newUpstream(t)
	s := newServer(t, up, files)
	for _, mode := range []string{"advanced", "basic"} {
		values := url.Values{"s1_mode": {mode}}
		body := post(t, s, "/klyfts/flow", values, unlocked()).Body.String()
		if strings.Count(body, `aria-current="step" tabindex="-1"`) != 1 {
			t.Fatal("expected one focus target before the fields")
		}
		if strings.Contains(body, "Advanced settings") != (mode == "advanced") {
			t.Errorf("incorrect step list for %q", mode)
		}
		if got, ok := hiddenField(body, "s1_mode"); !ok || got != mode {
			t.Errorf("lost future answer %q", mode)
		}
	}
	if got := up.calls(); len(got) != 0 {
		t.Fatalf("lookahead made requests: %v", got)
	}
}
