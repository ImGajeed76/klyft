package server

import (
	"slices"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/web"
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
	v.Set("enabled", "", web.ToggleOn)
	if got := v.One("enabled"); got != web.ToggleOn {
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
		if h.Field == "onscreen" {
			t.Error("a value the step renders a control for must not also be hidden")
		}
		if h.Field == "picked" {
			picked = append(picked, h.Value)
		}
	}
	if !slices.Equal(picked, []string{"alpha", "beta", "gamma"}) {
		t.Errorf("picked survived as %v, want all three", picked)
	}
}

func TestReviewItemPerType(t *testing.T) {
	toggle := reviewItem(&web.ElementView{
		Name: "enabled", Kind: string(config.ElementToggle), Value: web.ToggleOn,
		Values: []string{"", web.ToggleOn}, Checked: true,
	})
	if toggle.Value != web.ToggleOn {
		t.Errorf("toggle = %q, want %q", toggle.Value, web.ToggleOn)
	}

	multi := reviewItem(&web.ElementView{
		Name: "picked", Kind: string(config.ElementMultiselect),
		Value: "beta", Values: []string{"alpha", "beta"},
	})
	if multi.Value != "alpha, beta" {
		t.Errorf("multiselect = %q, want both", multi.Value)
	}

	named := reviewItem(&web.ElementView{Name: "cores", Kind: "number", Value: "2"})
	if named.Label != "cores" {
		t.Errorf("label = %q, want the name", named.Label)
	}

	secret := reviewItem(&web.ElementView{Name: "tok", Kind: string(config.ElementSecret)})
	if !secret.Secret {
		t.Error("a secret must be marked rather than shown")
	}
}

func TestReviewItemShowsAnOffToggleAsFalse(t *testing.T) {
	off := reviewItem(&web.ElementView{Name: "start", Kind: string(config.ElementToggle)})
	if off.Value != web.ToggleOff {
		t.Errorf("off toggle = %q, want %q", off.Value, web.ToggleOff)
	}
}
