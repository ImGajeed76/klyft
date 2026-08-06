package web

import (
	"fmt"
	"html/template"
	"strings"
)

// The mark is a K built from six tiles on a three by three grid: the left
// column filled, the centre cell, and the top and bottom of the right column.
//
// Described as coordinates rather than drawn as a path so the shape is legible
// here and stays on the grid. Column, then row, both zero-based.
var markTiles = [...][2]int{
	{0, 0}, {0, 1}, {0, 2}, // the stem
	{1, 1},         // the joint
	{2, 0}, {2, 2}, // the arms
}

// Mark geometry. Three tiles of six with two gaps of three fills a 24 unit box
// exactly, which is the same box every Lucide icon uses, so the logo sits on
// the same optical size as the icons beside it.
const (
	markBox  = 24
	markTile = 6
	markGap  = 3
	markRx   = 2
)

// markPaths renders the six tiles.
func markPaths(fill string) string {
	var b strings.Builder
	for _, t := range markTiles {
		x := t[0] * (markTile + markGap)
		y := t[1] * (markTile + markGap)
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="%d" fill="%s"/>`,
			x, y, markTile, markTile, markRx, fill)
	}
	return b.String()
}

// Mark is the logo for the page, sized in pixels.
//
// Filled with the primary token rather than a fixed colour, so it follows the
// configured theme and both light and dark without anything having to redraw
// it.
func Mark(size int) template.HTML {
	svg := fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" `+
			`role="img" aria-label="klyft" class="flex-none">%s</svg>`,
		size, size, markBox, markBox, markPaths("var(--color-primary)"))

	//nolint:gosec // G203: every value here is an int constant or a token name
	// klyft chose. Nothing from a config or an upstream reaches it.
	return template.HTML(svg)
}

// Favicon geometry. The mark is inset inside a rounded plate rather than
// bleeding to the edges, because a tab icon is drawn at 16px against a strip
// that may be any colour: without its own background the tiles dissolve into
// whatever is behind them.
const (
	faviconBox  = 32
	faviconPad  = 6
	faviconRx   = 8
	faviconMark = faviconBox - 2*faviconPad
)

// FaviconSVG is the browser tab icon: the mark on a rounded plate.
//
// Resolved colours rather than variables. A favicon is fetched as its own
// document, so it has nothing to inherit custom properties from and a var()
// would simply not paint. The dark theme's colours are used because a tab strip
// is dark more often than not, and a dark plate reads on a light one too.
func FaviconSVG(primary, background string) string {
	if primary == "" {
		primary = defaultMarkColor
	}
	if background == "" {
		background = defaultMarkPlate
	}

	// The mark is authored in a 24 unit box, so it is scaled to the inset area
	// rather than redrawn at another size.
	scale := float64(faviconMark) / float64(markBox)

	return fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d">`+
			`<rect width="%d" height="%d" rx="%d" fill="%s"/>`+
			`<g transform="translate(%d %d) scale(%g)">%s</g></svg>`,
		faviconBox, faviconBox,
		faviconBox, faviconBox, faviconRx, background,
		faviconPad, faviconPad, scale, markPaths(primary))
}

// Fallbacks from the built-in stylesheet, so a klyft with no configured theme
// still gets its own colours rather than black on transparent.
const (
	defaultMarkColor = "oklch(0.546 0.245 262.881)"
	defaultMarkPlate = "oklch(0.141 0.005 285.823)"
)
