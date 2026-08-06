package web

import (
	"strings"
	"testing"
)

// The mark is a K: the left column, the centre cell, and the top and bottom of
// the right column. Six tiles, and every one of them load-bearing. Lose one and
// it stops being a letter, which is not something a build failure would catch.
func TestMarkIsAK(t *testing.T) {
	svg := string(Mark(16))

	if got := strings.Count(svg, "<rect"); got != 6 {
		t.Errorf("the mark has %d tiles, want 6", got)
	}

	// Both ends of the grid must be drawn, or the shape is silently cropped.
	for _, corner := range []string{`x="0" y="0"`, `x="0" y="18"`, `x="18" y="0"`, `x="18" y="18"`} {
		if !strings.Contains(svg, corner) {
			t.Errorf("missing the tile at %s", corner)
		}
	}
	// The gaps are the letter. A tile at the top or bottom of the middle column
	// would fill the notches the K is made of.
	for _, gap := range []string{`x="9" y="0"`, `x="9" y="18"`} {
		if strings.Contains(svg, gap) {
			t.Errorf("a tile at %s fills a notch the K needs", gap)
		}
	}
}

// The on-page mark takes the theme's primary through a custom property, which
// is the only reason it follows light and dark without being redrawn.
func TestMarkFollowsTheTheme(t *testing.T) {
	svg := string(Mark(16))

	if !strings.Contains(svg, "var(--color-primary)") {
		t.Error("the mark must use the primary token, not a fixed colour")
	}
	if !strings.Contains(svg, `width="16" height="16"`) {
		t.Error("the requested size did not reach the element")
	}
	// It sits among navigation links, so a screen reader needs a name for it.
	if !strings.Contains(svg, `aria-label="klyft"`) {
		t.Error("the mark needs an accessible name")
	}
}

// A favicon is fetched as its own document, so it inherits nothing. A var()
// here would simply not paint, which is invisible until someone looks at a tab.
func TestFaviconResolvesItsColours(t *testing.T) {
	svg := FaviconSVG("oklch(0.5 0.2 30)", "oklch(0.1 0 0)")

	if strings.Contains(svg, "var(") {
		t.Error("a favicon cannot inherit custom properties; colours must be resolved")
	}
	for _, want := range []string{"oklch(0.5 0.2 30)", "oklch(0.1 0 0)"} {
		if !strings.Contains(svg, want) {
			t.Errorf("%q never reached the output", want)
		}
	}
	// The plate, then the six tiles.
	if got := strings.Count(svg, "<rect"); got != 7 {
		t.Errorf("got %d rects, want a plate plus six tiles", got)
	}
	if !strings.Contains(svg, `rx="8"`) {
		t.Error("the plate has lost its rounded corners")
	}
}

// An unthemed klyft still gets its own colours rather than black on nothing,
// which is what an empty fill would render as.
func TestFaviconFallsBackToTheBuiltInColours(t *testing.T) {
	svg := FaviconSVG("", "")

	if strings.Contains(svg, `fill=""`) {
		t.Fatal("an empty colour reached the output")
	}
	if !strings.Contains(svg, defaultMarkColor) || !strings.Contains(svg, defaultMarkPlate) {
		t.Error("the built-in colours are not being used as the fallback")
	}
}

// The mark is authored in a 24 unit box and scaled into the plate's inset, so
// there is one definition of the shape. If the padding and the scale ever
// disagree the tiles overflow the plate or float inside it.
func TestFaviconInsetMatchesItsScale(t *testing.T) {
	if faviconMark != faviconBox-2*faviconPad {
		t.Fatalf("the inset area (%d) does not match box %d less twice the padding %d",
			faviconMark, faviconBox, faviconPad)
	}
	if !strings.Contains(FaviconSVG("a", "b"), "translate(6 6)") {
		t.Error("the mark is not offset by the padding")
	}
}
