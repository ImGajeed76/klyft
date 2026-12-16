package icons

import (
	"strings"
	"testing"
)

// TestSetIsComplete guards the generated table. A truncated or malformed
// regeneration would otherwise be invisible until someone's sidebar went blank.
func TestSetIsComplete(t *testing.T) {
	if n := Count(); n < 1500 {
		t.Fatalf("only %d icons loaded; the generated table looks truncated", n)
	}
}

// TestIconsUsedByTemplates pins the names klyft's own markup asks for. These
// are not a config author's choice, so a rename upstream should fail here
// rather than silently drawing a box in klyft's own chrome.
func TestIconsUsedByTemplates(t *testing.T) {
	used := []string{
		"layout-dashboard", "server", "plus", "menu", "sun", "moon",
		"chevron-right", "chevron-left", "chevron-down", "check", "x",
		"circle-alert", "triangle-alert", "info",
		"loader-circle", "refresh-cw", "rotate-cw", "play",
		Fallback,
	}

	for _, name := range used {
		if !Has(name) {
			t.Errorf("klyft's own markup uses %q, which is not in the set", name)
		}
	}
}

func TestShapeFallsBack(t *testing.T) {
	shape, ok := Shape("definitely-not-an-icon")
	if ok {
		t.Fatal("an unknown name must report that it is unknown")
	}
	if shape == "" {
		t.Error("an unknown name must still yield a shape, so a row keeps its alignment")
	}

	fallback, _ := Shape(Fallback)
	if shape != fallback {
		t.Error("an unknown name should render the fallback shape")
	}
}

func TestShapesAreMarkupNotWrappers(t *testing.T) {
	shape, ok := Shape("server")
	if !ok {
		t.Fatal("server should exist")
	}
	// The outer <svg> is klyft's, so stroke width and caps stay consistent
	// across the set regardless of what upstream put on each file.
	if strings.Contains(shape, "<svg") || strings.Contains(shape, "</svg>") {
		t.Errorf("shape should carry no svg wrapper: %q", shape)
	}
	if !strings.Contains(shape, "<rect") {
		t.Errorf("server should contain its rects: %q", shape)
	}
}

func TestNamesAreSorted(t *testing.T) {
	names := Names()
	if len(names) < 2 {
		t.Fatal("expected many names")
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] > names[i] {
			t.Fatalf("names must be sorted for stable suggestions: %q before %q", names[i-1], names[i])
		}
	}
}

func TestWhitespaceIsTolerated(t *testing.T) {
	if !Has("  server  ") {
		t.Error("a name with surrounding whitespace should still resolve")
	}
}
