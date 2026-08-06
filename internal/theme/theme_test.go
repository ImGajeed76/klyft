package theme

import (
	"strings"
	"testing"
)

// The default is what the stylesheet already carries, so emitting it again in
// every page would be bytes that change nothing.
func TestDefaultEmitsNothing(t *testing.T) {
	if css := Default().CSS(); css != "" {
		t.Errorf("the default theme must add no CSS, got %q", css)
	}
	// An empty config means the default, not a broken theme.
	if css := (Theme{}).CSS(); css != "" {
		t.Errorf("an unset theme must add no CSS, got %q", css)
	}
	if errs := (Theme{}).Validate(); len(errs) != 0 {
		t.Errorf("an unset theme must be valid, got %v", errs)
	}
}

// Both modes have to be written. Emitting only :root leaves dark mode on the
// built-in palette, which reads as the theme half-applying.
func TestCSSCoversBothModes(t *testing.T) {
	css := Theme{BaseColor: "stone", Accent: "violet", Radius: "large"}.CSS()

	if !strings.HasPrefix(css, ":root{") || !strings.Contains(css, "}.dark{") {
		t.Fatalf("both modes must be written, got %q", css)
	}
	if !strings.Contains(css, "--radius:0.875rem;") {
		t.Error("large radius did not reach the output")
	}
	for _, token := range []string{"--background:", "--primary:", "--border:", "--sidebar:"} {
		if strings.Count(css, token) != 2 {
			t.Errorf("%s must appear once per mode, found %d", token, strings.Count(css, token))
		}
	}
}

// A base theme carries every token and an accent overrides a handful. Getting
// the layering backwards would give a violet theme stone's primary.
func TestAccentOverridesBase(t *testing.T) {
	stoneOnly := Theme{BaseColor: "stone", Accent: "stone", Radius: "default"}.CSS()
	withViolet := Theme{BaseColor: "stone", Accent: "violet", Radius: "default"}.CSS()

	if stoneOnly == withViolet {
		t.Fatal("changing the accent changed nothing")
	}

	// The accent moves primary; it must not move the neutrals.
	base := tokenValue(t, stoneOnly, "--background")
	if got := tokenValue(t, withViolet, "--background"); got != base {
		t.Errorf("the accent changed --background from %q to %q", base, got)
	}
	if tokenValue(t, stoneOnly, "--primary") == tokenValue(t, withViolet, "--primary") {
		t.Error("the accent did not change --primary")
	}
}

// The same theme must always render byte-identically, or the output cannot be
// diffed or cached. Ranging a map would reshuffle it on every call.
func TestCSSIsStable(t *testing.T) {
	th := Theme{BaseColor: "mist", Accent: "teal", Radius: "medium"}
	first := th.CSS()
	for range 8 {
		if got := th.CSS(); got != first {
			t.Fatal("CSS() is not stable between calls")
		}
	}
}

func TestValidateNamesWhatIsWrong(t *testing.T) {
	errs := Theme{BaseColor: "chartreuse", Accent: "octarine", Radius: "enormous"}.Validate()
	if len(errs) != 3 {
		t.Fatalf("want one error per bad field, got %v", errs)
	}
	// A diagnostic that does not say what is allowed leaves someone guessing.
	joined := errs[0].Error() + errs[1].Error() + errs[2].Error()
	for _, want := range []string{"chartreuse", "zinc", "octarine", "violet", "enormous", "large"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the errors never mention %q: %v", want, errs)
		}
	}
}

// Every name a preset can decode to must be a name the registry can render, or
// pasting a preset code produces a theme that silently does nothing.
func TestPresetNamesAreAllRenderable(t *testing.T) {
	for _, name := range presetThemes {
		if _, ok := registry.Themes[name]; !ok {
			t.Errorf("accent %q decodes from a preset but has no tokens", name)
		}
	}
	for _, name := range presetBaseColors {
		if css := (Theme{BaseColor: name, Accent: "red"}).CSS(); css == "" {
			t.Errorf("base colour %q decodes from a preset but renders nothing", name)
		}
	}
}

func tokenValue(t *testing.T, css, token string) string {
	t.Helper()
	i := strings.Index(css, token)
	if i < 0 {
		t.Fatalf("%s missing from the output", token)
	}
	rest := css[i+len(token)+1:]
	end := strings.Index(rest, ";")
	if end < 0 {
		t.Fatalf("%s has no terminating semicolon", token)
	}
	return rest[:end]
}
