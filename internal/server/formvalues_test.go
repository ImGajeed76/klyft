package server

import (
	"slices"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
)

// Two controls want different things from the same map, which is the whole
// reason a name holds a slice.
func TestFormValuesKeepsEveryValue(t *testing.T) {
	v := formValues{}
	v.Set("picked", "alpha", "beta", "gamma")

	if got := v.All("picked"); !slices.Equal(got, []string{"alpha", "beta", "gamma"}) {
		t.Errorf("All: got %v, want all three", got)
	}

	// The toggle rule: a hidden companion is posted before the box, so the last
	// value wins. Reading the first would make every toggle read as off.
	v.Set("enabled", "", ToggleOn)
	if got := v.One("enabled"); got != ToggleOn {
		t.Errorf("One: got %q, want the box to beat its companion", got)
	}
}

// A name posted with nothing in it is different from a name never posted, which
// is how an emptied field is told apart from an absent one.
func TestFormValuesHas(t *testing.T) {
	v := formValues{}
	v.Set("cleared", "")

	if !v.Has("cleared") {
		t.Error("an emptied field must still count as posted")
	}
	if v.Has("never") {
		t.Error("a name nobody posted must not count as posted")
	}
	if got := v.One("never"); got != "" {
		t.Errorf("One on an absent name = %q, want empty", got)
	}
}

// Every value has to survive into the next step. A multiselect carrying three
// choices needs three hidden inputs; one per name would silently drop two.
func TestHiddenValuesCarriesEveryValue(t *testing.T) {
	v := formValues{}
	v.Set("picked", "alpha", "beta", "gamma")
	v.Set("name", "web-01")
	v.Set("onscreen", "ignored")

	out := hiddenValues(v, map[string]bool{"onscreen": true})

	var picked []string
	for _, h := range out {
		if h.Name == "onscreen" {
			t.Error("a value the step renders a control for must not also be hidden")
		}
		if h.Name == "picked" {
			picked = append(picked, h.Value)
		}
	}
	if !slices.Equal(picked, []string{"alpha", "beta", "gamma"}) {
		t.Errorf("picked survived as %v, want all three", picked)
	}
}

// A toggle posts a hidden companion before its box, so joining every value
// renders ", true". Only a multiselect joins.
func TestReviewValuePerType(t *testing.T) {
	v := formValues{}
	v.Set("enabled", "", ToggleOn)
	v.Set("picked", "alpha", "beta")

	toggle := &config.Element{Name: "enabled", Type: config.ElementToggle}
	if got := reviewValue(toggle, v); got != ToggleOn {
		t.Errorf("toggle = %q, want %q", got, ToggleOn)
	}

	multi := &config.Element{Name: "picked", Type: config.ElementMultiselect}
	if got := reviewValue(multi, v); got != "alpha, beta" {
		t.Errorf("multiselect = %q, want both", got)
	}
}
