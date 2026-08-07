package server

import (
	"net/url"
	"testing"
)

// What each interaction costs the upstream, pinned rather than assumed.
//
// klyft holds no server state, so leaving a step means drawing the ones behind
// it again to check them. That is a real cost and the design accepts it, but
// "do not hammer the upstream" only means something if the number is written
// down: a change that makes Next cost ten calls should fail here rather than be
// noticed in production.
//
// The keystroke path is the one that fires constantly, and it stays at one.
func TestUpstreamCostPerInteraction(t *testing.T) {
	files := fixture()
	// A form whose options come from the upstream, which is the shape that
	// actually costs something.
	files["forms/pick.toml"] = `
[[request]]
use = "read"

[[element]]
name = "target"
type = "select"
label = "Target"
options = "{{ map(items, .id) }}"

  [[element.validate]]
  required = true

[output]
target = "{{ target }}"
`
	files["klyfts/flow.toml"] = `
title = "Flow"

[[step]]
form = "pick"

[[step]]
form = "pick"

[[submit]]
use = "write"

[submit.input]
target = "{{ target }}"
`

	for _, tc := range []struct {
		name string
		form url.Values
		want int
	}{
		{"first paint", nil, 1},
		{"a keystroke on step 0", url.Values{stepField: {"0"}, formField(0, "target"): {"a"}}, 1},
		{"Next from step 0", url.Values{stepField: {"0", "1"}, formField(0, "target"): {"a"}}, 2},
		{"arriving at the review", url.Values{
			stepField: {"1", "2"}, formField(0, "target"): {"a"}, formField(1, "target"): {"b"},
		}, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newUpstream(t)
			s := newServer(t, up, files)
			if tc.form == nil {
				get(t, s, "/klyfts/flow", unlocked())
			} else {
				post(t, s, "/klyfts/flow", tc.form, unlocked())
			}
			if got := len(up.calls()); got != tc.want {
				t.Errorf("%d upstream calls, want %d: %v", got, tc.want, up.calls())
			}
		})
	}
}
