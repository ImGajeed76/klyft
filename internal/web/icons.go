package web

import (
	"html/template"
	"strconv"
	"strings"

	"github.com/ImGajeed76/klyft/internal/icons"
)

// DefaultIconSize is used when a caller passes a size of zero or less.
const DefaultIconSize = 16

// Icon renders an icon at a given pixel size.
//
// The shape comes from the embedded Lucide table, so nothing is fetched at
// runtime and this is the only place SVG markup is written. AGENTS.md bans
// inline SVG in templates; calling this is what that rule means in a language
// with no icon component library.
//
// The result is template.HTML because the markup is klyft's own: the name is
// only ever a map lookup, and an unknown one falls back rather than being
// interpolated into the output.
func Icon(name string, size int) template.HTML {
	shape, _ := icons.Shape(name)
	if size <= 0 {
		size = DefaultIconSize
	}

	dim := strconv.Itoa(size)

	var b strings.Builder
	b.Grow(len(shape) + 256)
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="`)
	b.WriteString(dim)
	b.WriteString(`" height="`)
	b.WriteString(dim)
	b.WriteString(`" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" `)
	b.WriteString(`stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">`)
	b.WriteString(shape)
	b.WriteString(`</svg>`)

	return template.HTML(b.String()) //nolint:gosec // shape comes from the embedded table, never from input
}
