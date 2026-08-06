package web

import (
	"html/template"
	"sort"
	"strconv"
	"strings"
)

// Icons are Lucide, vendored as shape data rather than fetched.
//
// A klyft may run on a segment with no route out, so nothing is loaded from a
// CDN at runtime. Vendoring also means AGENTS.md's rule against inline SVG holds
// in a language with no icon library: this file is the icon library, and markup
// calls [Icon] rather than writing paths.
//
// Shapes are taken verbatim from lucide-icons/lucide. Only the outer <svg>
// wrapper is ours, so stroke width and line caps stay consistent with upstream.
var iconShapes = map[string]string{
	"box":              `<path d="M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z" /> <path d="m3.3 7 8.7 5 8.7-5" /> <path d="M12 22V12" />`,
	"check":            `<path d="M20 6 9 17l-5-5" />`,
	"chevron-down":     `<path d="m6 9 6 6 6-6" />`,
	"chevron-right":    `<path d="m9 18 6-6-6-6" />`,
	"circle-alert":     `<circle cx="12" cy="12" r="10" /> <line x1="12" x2="12" y1="8" y2="12" /> <line x1="12" x2="12.01" y1="16" y2="16" />`,
	"external-link":    `<path d="M15 3h6v6" /> <path d="M10 14 21 3" /> <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />`,
	"info":             `<circle cx="12" cy="12" r="10" /> <path d="M12 16v-4" /> <path d="M12 8h.01" />`,
	"layout-dashboard": `<rect width="7" height="9" x="3" y="3" rx="1" /> <rect width="7" height="5" x="14" y="3" rx="1" /> <rect width="7" height="9" x="14" y="12" rx="1" /> <rect width="7" height="5" x="3" y="16" rx="1" />`,
	"loader-circle":    `<path d="M21 12a9 9 0 1 1-6.219-8.56" />`,
	"menu":             `<path d="M4 5h16" /> <path d="M4 12h16" /> <path d="M4 19h16" />`,
	"moon":             `<path d="M20.985 12.486a9 9 0 1 1-9.473-9.472c.405-.022.617.46.402.803a6 6 0 0 0 8.268 8.268c.344-.215.825-.004.803.401" />`,
	"play":             `<path d="M5 5a2 2 0 0 1 3.008-1.728l11.997 6.998a2 2 0 0 1 .003 3.458l-12 7A2 2 0 0 1 5 19z" />`,
	"plus":             `<path d="M5 12h14" /> <path d="M12 5v14" />`,
	"refresh-cw":       `<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8" /> <path d="M21 3v5h-5" /> <path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16" /> <path d="M8 16H3v5" />`,
	"rotate-cw":        `<path d="M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8" /> <path d="M21 3v5h-5" />`,
	"server":           `<rect width="20" height="8" x="2" y="2" rx="2" ry="2" /> <rect width="20" height="8" x="2" y="14" rx="2" ry="2" /> <line x1="6" x2="6.01" y1="6" y2="6" /> <line x1="6" x2="6.01" y1="18" y2="18" />`,
	"square":           `<rect width="18" height="18" x="3" y="3" rx="2" />`,
	"sun":              `<circle cx="12" cy="12" r="4" /> <path d="M12 2v2" /> <path d="M12 20v2" /> <path d="m4.93 4.93 1.41 1.41" /> <path d="m17.66 17.66 1.41 1.41" /> <path d="M2 12h2" /> <path d="M20 12h2" /> <path d="m6.34 17.66-1.41 1.41" /> <path d="m19.07 4.93-1.41 1.41" />`,
	"trash-2":          `<path d="M10 11v6" /> <path d="M14 11v6" /> <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6" /> <path d="M3 6h18" /> <path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />`,
	"triangle-alert":   `<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3" /> <path d="M12 9v4" /> <path d="M12 17h.01" />`,
	"x":                `<path d="M18 6 6 18" /> <path d="m6 6 12 12" />`,
}

// FallbackIcon stands in for a name klyft does not have.
//
// A config author picks icon names freely, so an unknown one is ordinary rather
// than exceptional. Rendering a neutral shape keeps the row's alignment intact;
// rendering nothing would shift every label in the sidebar.
const FallbackIcon = "box"

// Icon renders an icon at a given pixel size.
//
// The result is template.HTML because it is markup klyft generated from its own
// vendored table, never from user input: the name is looked up, and anything
// unknown falls back rather than being interpolated.
func Icon(name string, size int) template.HTML {
	shape, ok := iconShapes[strings.TrimSpace(name)]
	if !ok {
		shape = iconShapes[FallbackIcon]
	}
	if size <= 0 {
		size = 16
	}

	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="`)
	b.WriteString(strconv.Itoa(size))
	b.WriteString(`" height="`)
	b.WriteString(strconv.Itoa(size))
	b.WriteString(`" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" `)
	b.WriteString(`stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">`)
	b.WriteString(shape)
	b.WriteString(`</svg>`)

	return template.HTML(b.String()) //nolint:gosec // shape comes from the vendored table above, never from input
}

// HasIcon reports whether a name is known, so `klyft verify` can warn about a
// config naming one that will silently fall back.
func HasIcon(name string) bool {
	_, ok := iconShapes[strings.TrimSpace(name)]
	return ok
}

// IconNames lists every available icon, sorted, for diagnostics and suggestions.
func IconNames() []string {
	out := make([]string, 0, len(iconShapes))
	for name := range iconShapes {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
