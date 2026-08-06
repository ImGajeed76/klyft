// Package theme turns a config's colour choices into the custom properties the
// stylesheet is built from.
//
// klyft's CSS is two layers: a ramp of OKLCH steps, and semantic tokens defined
// entirely in terms of that ramp. Nothing outside the ramp names a colour. So
// restyling the whole interface is a matter of moving a hue, and that is what
// this package exists to let a config do.
//
// The vocabularies below are transcribed from shadcn and read exactly like
// their source, so they can be diffed against it. That is why goconst is off
// for this file: naming the repeated literals would hide the only thing that
// matters, which is that the order and contents match.
//
//nolint:goconst // see above
package theme

import "strings"

// A shadcn preset code carries every choice in the string itself.
//
// There is no server and no lookup: the code is a base62 integer with a version
// character in front, and each field is a slice of bits at a fixed offset. That
// is what makes it usable here, in a binary with no network at startup.
//
// The rules that keep old codes readable are shadcn's, and this must follow
// them exactly: never reorder a vocabulary, only append; index 0 is the
// default; an index past the end of a vocabulary falls back to that default.
const (
	presetV1 = 'a' // eight fields, 40 bits
	presetV2 = 'b' // adds chartColor and fontHeading, 51 bits
)

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// presetField is one slice of the packed integer.
type presetField struct {
	key    string
	values []string
	bits   uint
}

// Vocabularies, in shadcn's order. The order is the encoding, so these are
// pinned by TestPresetVocabulariesAreFrozen rather than tidied.
var (
	presetMenuColors  = []string{"default", "inverted", "default-translucent", "inverted-translucent"}
	presetMenuAccents = []string{"subtle", "bold"}
	presetRadii       = []string{"default", "none", "small", "medium", "large"}
	presetFonts       = []string{
		"inter", "noto-sans", "nunito-sans", "figtree", "roboto", "raleway",
		"dm-sans", "public-sans", "outfit", "jetbrains-mono", "merriweather",
		"playfair-display", "noto-serif", "roboto-slab", "oxanium", "manrope",
		"space-grotesk", "montserrat", "ibm-plex-sans", "source-sans-3",
		"instrument-sans", "eb-garamond", "instrument-serif",
	}
	presetIconLibraries = []string{"lucide", "tabler", "hugeicons", "phosphor", "remixicon"}
	presetThemes        = []string{
		"neutral", "stone", "zinc", "amber", "blue", "cyan", "emerald",
		"fuchsia", "green", "indigo", "lime", "orange", "pink", "purple",
		"red", "rose", "sky", "teal", "violet", "yellow", "mauve", "olive",
		"mist", "taupe",
	}
	presetBaseColors = []string{"neutral", "stone", "zinc", "mauve", "olive", "mist", "taupe"}
	presetStyles     = []string{"nova", "vega", "maia", "lyra", "mira", "luma", "sera", "rhea"}
)

func presetFields(version byte) []presetField {
	v1 := make([]presetField, 0, 10)
	v1 = append(v1,
		presetField{"menu_color", presetMenuColors, 3},
		presetField{"menu_accent", presetMenuAccents, 3},
		presetField{"radius", presetRadii, 4},
		presetField{"font", presetFonts, 6},
		presetField{"icon_library", presetIconLibraries, 6},
		presetField{"theme", presetThemes, 6},
		presetField{"base_color", presetBaseColors, 6},
		presetField{"style", presetStyles, 6},
	)
	if version == presetV1 {
		return v1
	}
	return append(v1,
		presetField{"chart_color", presetThemes, 6},
		presetField{"font_heading", append([]string{"inherit"}, presetFonts...), 5},
	)
}

// Preset is a decoded shadcn preset code.
//
// Every field is decoded, including the ones klyft cannot act on, so that
// Unsupported can name them. Silently dropping half of what someone pasted
// would leave them adjusting a picker that changes nothing.
type Preset struct {
	BaseColor string
	Theme     string
	Radius    string

	// Fields klyft decodes but does not use. Kept so a diagnostic can say so.
	Font        string
	FontHeading string
	IconLibrary string
	Style       string
	ChartColor  string
	MenuColor   string
	MenuAccent  string
}

// DecodePreset reads a shadcn preset code such as "b37aQi".
//
// The second return is false for anything that is not one, which includes an
// empty string: a config that names no preset is not a config with a broken
// one.
func DecodePreset(code string) (Preset, bool) {
	if len(code) < 2 {
		return Preset{}, false
	}
	version := code[0]
	if version != presetV1 && version != presetV2 {
		return Preset{}, false
	}

	packed, ok := fromBase62(code[1:])
	if !ok {
		return Preset{}, false
	}

	out := make(map[string]string)
	var offset uint
	for _, f := range presetFields(version) {
		// Division and modulo rather than shifts, mirroring shadcn's own
		// decoder: it uses arithmetic because JavaScript bitwise operators
		// truncate to 32 bits, and 51 bits do not fit.
		index := (packed / (1 << offset)) % (1 << f.bits)

		// Past the end of a vocabulary means a code written by a newer shadcn
		// that appended values. Falling back to the default is what keeps an
		// old decoder able to read a new code at all.
		if index >= uint64(len(f.values)) {
			index = 0
		}
		out[f.key] = f.values[index]
		offset += f.bits
	}

	// A v1 code predates fontHeading, and shadcn backfills it rather than
	// leaving it unset, so a v1 and a v2 code describing the same design decode
	// alike. Chart colour gets no such treatment and stays absent.
	if version == presetV1 {
		out["font_heading"] = "inherit"
	}

	return Preset{
		BaseColor:   out["base_color"],
		Theme:       out["theme"],
		Radius:      out["radius"],
		Font:        out["font"],
		FontHeading: out["font_heading"],
		IconLibrary: out["icon_library"],
		Style:       out["style"],
		ChartColor:  out["chart_color"],
		MenuColor:   out["menu_color"],
		MenuAccent:  out["menu_accent"],
	}, true
}

// Unsupported names the parts of a preset klyft cannot honour, so verify can
// say so rather than leaving someone to wonder why half their choices did
// nothing.
//
// klyft ships one icon set, embeds no fonts, and has no charts or component
// style variants. Those are not gaps to fill later: shipping font files would
// break the single-binary promise, and a chart would have to assume a shape the
// upstream's data does not have.
func (p Preset) Unsupported() []string {
	var out []string
	if p.Style != "" && p.Style != presetStyles[0] {
		out = append(out, "style")
	}
	if p.Font != "" && p.Font != presetFonts[0] {
		out = append(out, "font")
	}
	if p.FontHeading != "" && p.FontHeading != "inherit" {
		out = append(out, "font_heading")
	}
	if p.IconLibrary != "" && p.IconLibrary != presetIconLibraries[0] {
		out = append(out, "icon_library")
	}
	if p.ChartColor != "" && p.ChartColor != presetThemes[0] {
		out = append(out, "chart_color")
	}
	return out
}

func fromBase62(s string) (uint64, bool) {
	var n uint64
	for i := range len(s) {
		d := strings.IndexByte(base62, s[i])
		if d < 0 {
			return 0, false
		}
		// A code long enough to overflow is not a code anyone generated; the
		// widest real one is 51 bits.
		if n > (1<<58)/62 {
			return 0, false
		}
		n = n*62 + uint64(d)
	}
	return n, true
}
