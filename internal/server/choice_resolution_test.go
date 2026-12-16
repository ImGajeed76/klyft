package server

import (
	"net/url"
	"slices"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
	"github.com/ImGajeed76/klyft/internal/web"
)

// Each case starts with a real selection. A form's hidden fields and a
// dashboard bookmark should agree on what survives a new observation.
// Losing a label can hold an action without losing a verified lookup key.
func TestChoiceResolution(t *testing.T) {
	s := newServer(t, newUpstream(t), fixture())
	for _, kind := range []config.ElementType{config.ElementSelect, config.ElementRadio, config.ElementMultiselect} {
		for _, mode := range []string{"manual", "automatic"} {
			t.Run(string(kind)+"/"+mode, func(t *testing.T) {
				checkChoiceResolution(t, s, kind, mode == "automatic")
			})
		}
	}
}

func checkChoiceResolution(t *testing.T, s *Server, kind config.ElementType, automatic bool) {
	t.Helper()
	const field = "target"
	original := []string{"a"}
	survivors := []string{""}
	var def any = "a"
	if kind == config.ElementMultiselect {
		original = []string{"a", "b"}
		survivors = []string{"b"}
		def = []any{"a", "b"}
	}
	for _, tc := range []struct {
		name                                 string
		list, rule, label                    config.Expr
		remaining                            []string
		answerUnknown, labelUnknown, removed bool
	}{
		{"ordinary", "items", "", "", original, false, false, false},
		{"list error", "empty[0]", "", "", original, true, false, false},
		{"duplicate key", "['b','b']", "", "", original, true, false, false},
		{"unknown rule", "items", "empty[0]", "", original, true, false, false},
		{"missing name", "items", "", "empty[0]", original, false, true, false},
		{"removed", "['b']", "", "", survivors, false, false, true},
		{"disabled", "items", "option == 'a'", "", survivors, false, false, true},
		{"empty list", "[]", "empty[0]", "empty[0]", []string{""}, false, false, true},
		{"removed with unknown rule", "['b']", "empty[0]", "", survivors, true, false, true},
		{"disabled with another rule error", "items", "option == 'a' || empty[0]", "", survivors, true, false, true},
		{"malformed after rule error", "['b','b']", "empty[0]", "", original, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expression := func(src config.Expr) config.Expr {
				if src == "" {
					return ""
				}
				return "{{ " + src + " }}"
			}
			e := config.Element{
				Name:           field,
				Type:           kind,
				Options:        config.Value{Expr: expression(tc.list)},
				Default:        config.Value{Literal: def},
				OptionDisabled: expression(tc.rule),
				OptionLabel:    expression(tc.label),
			}
			local := bindings{
				values:       eval.Scope{"items": []any{"a", "b"}, "empty": []any{}},
				failed:       map[string]bool{},
				unidentified: map[string]bool{},
			}
			posted := formValues{field: original}
			if automatic {
				posted.Set(autoPrefix+field, "1")
			}
			control, _, _ := s.buildElement(&e, posted, "", local)
			if local.failed[field] != tc.answerUnknown || local.forActions().failed[field] != (tc.answerUnknown || tc.labelUnknown) {
				t.Errorf("unexpected availability for lookup %v, action %v", local.failed, local.forActions().failed)
			}
			if tc.answerUnknown && control.Answer != nil {
				t.Error("published an unverified choice")
			}
			if tc.labelUnknown && (control.Answer == nil || len(control.Options) != 0) {
				t.Error("expected a verified key and no displayed names")
			}
			query := url.Values{}
			syncFilter(query, &e, &control, posted)
			rememberSelections(posted, []web.ElementView{control})
			if !slices.Equal(posted[field], tc.remaining) || !slices.Equal(query[field], tc.remaining) || posted.Has(autoPrefix+field) != (automatic && !tc.removed) {
				t.Errorf("remembered %v, bookmark %v, want %q", posted, query, tc.remaining)
			}
		})
	}
}
