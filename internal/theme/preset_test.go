package theme

import (
	"slices"
	"strings"
	"testing"
)

// Expected values produced by shadcn's own decodePreset, run against the real
// module rather than transcribed from reading it. A decoder that agrees with a
// hand-copy of the spec but not with the encoder is worse than none: someone
// pastes a code from the picker and gets a different theme than they designed.
func TestDecodePresetMatchesShadcn(t *testing.T) {
	cases := []struct {
		code                                    string
		base, theme, radius, font, style, icons string
		chart, heading, menuColour, menuAccent  string
	}{
		{"b37aQi", "neutral", "orange", "default", "inter", "nova", "lucide", "neutral", "inherit", "default", "subtle"},
		{"b0", "neutral", "neutral", "default", "inter", "nova", "lucide", "neutral", "inherit", "default", "subtle"},
		{"b1", "neutral", "neutral", "default", "inter", "nova", "lucide", "neutral", "inherit", "inverted", "subtle"},
		{"bZZZ", "neutral", "neutral", "default", "raleway", "nova", "hugeicons", "neutral", "inherit", "inverted", "subtle"},
		{"b2Kx9Q", "neutral", "green", "default", "outfit", "nova", "lucide", "neutral", "inherit", "default", "subtle"},
		// Every field saturated. Indices past a vocabulary fall back to its
		// default, which is what lets an old decoder read a newer code.
		{"bzzzzzz", "neutral", "neutral", "default", "inter", "lyra", "lucide", "neutral", "inherit", "default", "subtle"},
		// A v1 code has no chartColor field at all.
		{"a0", "neutral", "neutral", "default", "inter", "nova", "lucide", "", "inherit", "default", "subtle"},
	}

	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			got, ok := DecodePreset(tc.code)
			if !ok {
				t.Fatalf("DecodePreset(%q) refused a code shadcn accepts", tc.code)
			}
			for _, f := range []struct{ name, got, want string }{
				{"base_color", got.BaseColor, tc.base},
				{"theme", got.Theme, tc.theme},
				{"radius", got.Radius, tc.radius},
				{"font", got.Font, tc.font},
				{"style", got.Style, tc.style},
				{"icon_library", got.IconLibrary, tc.icons},
				{"chart_color", got.ChartColor, tc.chart},
				{"font_heading", got.FontHeading, tc.heading},
				{"menu_color", got.MenuColor, tc.menuColour},
				{"menu_accent", got.MenuAccent, tc.menuAccent},
			} {
				if f.got != f.want {
					t.Errorf("%s = %q, want %q", f.name, f.got, f.want)
				}
			}
		})
	}
}

// A config that names no preset is not a config with a broken one, so the
// caller has to be able to tell those apart.
func TestDecodePresetRejectsNonsense(t *testing.T) {
	for _, code := range []string{
		"", "b", "a", "x0", "b!!", "b-1", "37aQi",
		strings.Repeat("z", 40), // long enough to overflow
	} {
		if _, ok := DecodePreset(code); ok {
			t.Errorf("DecodePreset(%q) accepted something that is not a preset", code)
		}
	}
}

// klyft ships one icon set, embeds no fonts and draws no charts. Saying so is
// the difference between a picker that half works and one that explains itself.
func TestUnsupportedNamesWhatKlyftIgnores(t *testing.T) {
	// A default preset asks for nothing klyft cannot give.
	plain, _ := DecodePreset("b0")
	if got := plain.Unsupported(); len(got) != 0 {
		t.Errorf("a default preset needs no warning, got %v", got)
	}

	// This one picks raleway and hugeicons, neither of which klyft has.
	fancy, _ := DecodePreset("bZZZ")
	got := fancy.Unsupported()
	for _, want := range []string{"font", "icon_library"} {
		if !slices.Contains(got, want) {
			t.Errorf("%v does not mention %q", got, want)
		}
	}

	// The parts klyft does honour must never be reported as ignored.
	for _, never := range []string{"base_color", "theme", "radius"} {
		if slices.Contains(got, never) {
			t.Errorf("%q is honoured and must not be listed as unsupported", never)
		}
	}
}

// The vocabularies are the encoding. Reordering one silently changes what every
// existing code means, so their order is pinned rather than tidied.
func TestPresetVocabulariesAreFrozen(t *testing.T) {
	if presetThemes[0] != "neutral" || presetThemes[4] != "blue" || len(presetThemes) != 24 {
		t.Error("the theme vocabulary moved; every existing preset code now decodes differently")
	}
	if presetBaseColors[0] != "neutral" || len(presetBaseColors) != 7 {
		t.Error("the base colour vocabulary moved")
	}
	if presetRadii[0] != "default" || presetRadii[1] != "none" {
		t.Error("radius order moved; index 0 must stay the default")
	}
	if presetStyles[0] != "nova" || len(presetStyles) != 8 {
		t.Error("the style vocabulary moved")
	}
}
