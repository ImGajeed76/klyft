package theme

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// shadcn's own token tables, dumped from its themes registry.
//
// Embedded rather than fetched or generated: klyft is one binary that reads
// config and talks to an upstream, and a theme that needed a network call at
// startup would break that. 36KB is a cheap price for every palette their
// picker can produce.
//
//go:embed data/shadcn-themes.json
var themeData []byte

// tokenSet is one theme's variables, keyed by shadcn's names.
type tokenSet struct {
	Light map[string]string `json:"light"`
	Dark  map[string]string `json:"dark"`
}

type themeRegistry struct {
	Base   []string            `json:"base"`
	Themes map[string]tokenSet `json:"themes"`
}

var registry = mustLoadRegistry()

func mustLoadRegistry() themeRegistry {
	var r themeRegistry
	if err := json.Unmarshal(themeData, &r); err != nil {
		// The file is embedded at build time, so a failure here is a broken
		// build rather than anything a config or an upstream can cause.
		panic("theme: embedded token data is unreadable: " + err.Error())
	}
	return r
}

// Theme is what a config asks for.
//
// Named exactly as shadcn names them, so a design built in their picker
// transfers by copying the words rather than by translating them.
type Theme struct {
	// BaseColor supplies the neutrals: backgrounds, borders, muted text.
	BaseColor string
	// Accent overrides primary and the chart ramp on top of the base.
	Accent string
	// Radius names one of shadcn's five sizes.
	Radius string
}

// BaseColors lists the neutral palettes a config may name, sorted so a
// diagnostic reads the same way twice.
func BaseColors() []string { return sorted(registry.Base) }

// Accents lists the accent palettes a config may name.
func Accents() []string {
	out := make([]string, 0, len(registry.Themes))
	for name := range registry.Themes {
		out = append(out, name)
	}
	return sorted(out)
}

// Radii lists the corner sizes a config may name.
func Radii() []string { return sorted(presetRadii) }

func sorted(in []string) []string {
	out := slices.Clone(in)
	sort.Strings(out)
	return out
}

// Default is what klyft looks like when a config says nothing.
//
// Preset b3Z38FSGjA, which is what the stylesheet already carries. Naming it
// here as well means the generated block and the built-in default cannot drift
// apart without a test noticing.
func Default() Theme {
	return Theme{BaseColor: defaultBase, Accent: defaultAccent, Radius: defaultRadius}
}

// The default, spelled once. These are preset b3Z38FSGjA.
const (
	// radiusNone is the one radius with special handling, so it is named.
	radiusNone = "none"

	defaultBase   = "zinc"
	defaultAccent = "blue"
	defaultRadius = "small"
)

// Validate reports what klyft cannot honour, in the order a reader would fix
// it. An empty field is not an error: it means the default.
func (t Theme) Validate() []error {
	var out []error
	if t.BaseColor != "" && !slices.Contains(registry.Base, t.BaseColor) {
		out = append(out, fmt.Errorf("unknown base_color %q, want one of: %s",
			t.BaseColor, strings.Join(BaseColors(), ", ")))
	}
	if t.Accent != "" {
		if _, ok := registry.Themes[t.Accent]; !ok {
			out = append(out, fmt.Errorf("unknown accent %q, want one of: %s",
				t.Accent, strings.Join(Accents(), ", ")))
		}
	}
	if t.Radius != "" && !slices.Contains(presetRadii, t.Radius) {
		out = append(out, fmt.Errorf("unknown radius %q, want one of: %s",
			t.Radius, strings.Join(Radii(), ", ")))
	}
	return out
}

// withDefaults fills in whatever the config left unsaid.
func (t Theme) withDefaults() Theme {
	d := Default()
	if t.BaseColor == "" {
		t.BaseColor = d.BaseColor
	}
	if t.Accent == "" {
		t.Accent = d.Accent
	}
	if t.Radius == "" {
		t.Radius = d.Radius
	}
	return t
}

// tokenOrder fixes the order variables are written in, so the same theme always
// produces byte-identical CSS. Ranging a map would reshuffle it on every render
// and make the output impossible to diff or cache.
var tokenOrder = []string{
	"background", "foreground",
	"card", "card-foreground",
	"popover", "popover-foreground",
	"primary", "primary-foreground",
	"secondary", "secondary-foreground",
	"muted", "muted-foreground",
	"accent", "accent-foreground",
	"destructive",
	"border", "input", "ring",
	"chart-1", "chart-2", "chart-3", "chart-4", "chart-5",
	"sidebar", "sidebar-foreground",
	"sidebar-primary", "sidebar-primary-foreground",
	"sidebar-accent", "sidebar-accent-foreground",
	"sidebar-border", "sidebar-ring",
}

// CSS renders the theme as a stylesheet fragment overriding the built-in
// tokens.
//
// Returns empty for the default, because the stylesheet already carries it and
// repeating it in every page would be bytes that change nothing.
func (t Theme) CSS() string {
	t = t.withDefaults()
	if t == Default() {
		return ""
	}

	base, ok := registry.Themes[t.BaseColor]
	if !ok {
		return ""
	}
	// An accent that is not a theme leaves the base untouched, which is the
	// same thing Validate already reported.
	accent := registry.Themes[t.Accent]

	var b strings.Builder
	b.WriteString(":root{")
	if rem, found := radiusRem[t.Radius]; found {
		fmt.Fprintf(&b, "--radius:%s;", rem)

		// The derived steps are calc(--radius ± 4px), so "none" would still
		// leave cards at 4px. shadcn does the same, but a config that says none
		// and gets rounded corners is a config that lied, so the whole scale is
		// flattened here. Every other size keeps their arithmetic.
		if t.Radius == radiusNone {
			b.WriteString("--radius-sm:0px;--radius-md:0px;--radius-lg:0px;--radius-xl:0px;")
		}
	}
	writeTokens(&b, base.Light, accent.Light)
	b.WriteString("}.dark{")
	writeTokens(&b, base.Dark, accent.Dark)
	b.WriteString("}")
	return b.String()
}

// writeTokens layers an accent over a base.
//
// A base theme carries every token; an accent carries only the handful it
// changes, primary and the chart ramp among them. That split is shadcn's, and
// it is what lets the two choices be made independently.
func writeTokens(b *strings.Builder, base, accent map[string]string) {
	for _, name := range tokenOrder {
		value, ok := accent[name]
		if !ok {
			value, ok = base[name]
		}
		if !ok {
			continue
		}
		fmt.Fprintf(b, "--%s:%s;", name, value)
	}
}

// Resolve turns a config's theme block into a Theme.
//
// A preset code supplies the starting point and any field named explicitly
// wins over it. That order is what lets someone paste a code from the picker
// and then change their mind about one thing without having to re-generate it.
//
// The second return names preset fields klyft cannot honour, so verify can say
// so rather than leaving someone to wonder why the font never changed.
func Resolve(preset, baseColor, accent, radius string) (Theme, []string, error) {
	t := Theme{BaseColor: baseColor, Accent: accent, Radius: radius}

	if preset == "" {
		return t, nil, nil
	}

	p, ok := DecodePreset(preset)
	if !ok {
		return t, nil, fmt.Errorf("preset %q is not a shadcn preset code", preset)
	}

	if t.BaseColor == "" {
		t.BaseColor = p.BaseColor
	}
	if t.Accent == "" {
		t.Accent = p.Theme
	}
	if t.Radius == "" {
		t.Radius = p.Radius
	}
	return t, p.Unsupported(), nil
}

// PrimaryDark returns the theme's dark-mode primary colour.
//
// For the favicon, which is fetched as its own document and so cannot inherit a
// custom property from any page. Empty when the theme is the built-in default,
// which the caller answers with the value already in the stylesheet.
func (t Theme) PrimaryDark() string {
	t = t.withDefaults()
	if accent, ok := registry.Themes[t.Accent]; ok {
		if v, found := accent.Dark["primary"]; found {
			return v
		}
	}
	if base, ok := registry.Themes[t.BaseColor]; ok {
		return base.Dark["primary"]
	}
	return ""
}

// BackgroundDark returns the theme's dark-mode background colour, for the
// favicon's plate.
//
// The background token rather than the card one, deliberately. A tab strip is
// usually dark, and the card colour sits close enough to it that the plate
// dissolves and the mark reads as loose dots; background is darker than typical
// chrome, so the square keeps a visible edge either way.
//
// Always from the base theme, since an accent never defines a background.
func (t Theme) BackgroundDark() string {
	t = t.withDefaults()
	if base, ok := registry.Themes[t.BaseColor]; ok {
		return base.Dark["background"]
	}
	return ""
}

// The length each radius name means, from shadcn's own table.
//
//nolint:goconst // a lookup table reads as a table, not as named constants
var radiusRem = map[string]string{
	radiusNone: "0rem",
	"small":    "0.45rem",
	"default":  "0.5rem",
	"medium":   "0.625rem",
	"large":    "0.875rem",
}
