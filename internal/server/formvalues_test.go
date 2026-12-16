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
	if toggle.Value != "Yes" {
		t.Errorf("checked toggle = %q, want Yes", toggle.Value)
	}

	multi := reviewItem(&web.ElementView{
		Name: "picked", Kind: string(config.ElementMultiselect),
		Options: []web.OptionView{{Label: "Alpha", Selected: true}, {Label: "Beta", Selected: true}},
	})
	if multi.Value != "Alpha, Beta" {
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

func TestReviewItemShowsAnOffToggleAsNo(t *testing.T) {
	off := reviewItem(&web.ElementView{Name: "start", Kind: string(config.ElementToggle)})
	if off.Value != "No" {
		t.Errorf("unchecked toggle = %q, want No", off.Value)
	}
}

func TestAutomaticReviewSuppressesOnlyRedundantSingleRowHeadings(t *testing.T) {
	var state klyftState
	project := web.ElementView{Name: "project", Label: "Project", Collects: true}
	region := web.ElementView{Name: "region", Label: "Region", Collects: true}
	state.addReview("Project", []web.ElementView{{Kind: "label"}, project}, 3)
	state.addReview("Destination", []web.ElementView{region}, 3)
	state.addReview("Project", []web.ElementView{project, region}, 3)
	groups := make([]string, 0, len(state.review))
	for _, item := range state.review {
		groups = append(groups, item.Group)
	}
	if !slices.Equal(groups, []string{"", "Destination", "Project", ""}) {
		t.Errorf("review headings %q", groups)
	}
}

func TestCustomReviewKeepsToggleExpressionOutput(t *testing.T) {
	s := newServer(t, newUpstream(t), fixture())
	k := &config.Klyft{
		Review:      map[string]any{"Enabled": "{{ flag }}"},
		ReviewOrder: []string{"Enabled"},
	}
	for _, want := range []string{"true", "false"} {
		got := s.reviewItems(k, klyftState{scope: map[string]any{"flag": want == "true"}})
		if len(got) != 1 || got[0].Value != want {
			t.Errorf("custom review for %q = %+v", want, got)
		}
	}
}
