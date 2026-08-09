package web

import (
	"strings"
	"testing"
)

// The cases a quantity widget is actually broken by are the ones at the edges
// of its data, so they are the ones pinned here.
func TestATrackNeverLeavesItsOwnBox(t *testing.T) {
	for _, tc := range []struct {
		name         string
		value, scale float64
		want         string
	}{
		{"empty", 0, 100, "100"},
		{"part way", 72, 100, "28"},
		{"exactly full", 100, 100, "0"},
		// klyft cannot know whether this is a bug or deliberate overcommit, so
		// the bar fills and the number beside it still says 110.
		{"past the scale", 110, 100, "0"},
		{"negative value", -20, 100, "100"},
		// Nothing is a fraction of nothing, and a negative scale is a config
		// mistake rather than a mirror.
		{"scale of zero", 40, 0, "100"},
		{"negative scale", 40, -100, "100"},
		// Geometry is rounded to two decimals; the number printed beside it is
		// not, since that one is what the API actually said.
		{"fractional", 1, 3, "66.67"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := string(Track(tc.value, tc.scale, "", "Disk").Fill)
			want := "transform:translateX(-" + tc.want + "%)"
			if got != want {
				t.Errorf("Track(%v, %v).Fill = %q, want %q", tc.value, tc.scale, got, want)
			}
		})
	}
}

// Percent is what a screen reader is read, so it has to agree with the shape
// rather than being the raw number over again.
func TestWhatAScreenReaderHearsMatchesWhatIsDrawn(t *testing.T) {
	if got := Track(110, 100, "", "Disk").Percent; got != "100" {
		t.Errorf("an overfull track announces %q, but draws full", got)
	}
	if got := Track(25, 100, "", "Disk").Percent; got != "25" {
		t.Errorf("Percent = %q, want 25", got)
	}
}

func TestSparklineHandlesTheSeriesThatBreakIt(t *testing.T) {
	t.Run("no points draws nothing at all", func(t *testing.T) {
		if got := Sparkline(nil); got != nil {
			t.Errorf("an empty series produced %+v, want nil so the empty state shows", got)
		}
	})

	t.Run("one point has no line to close", func(t *testing.T) {
		got := Sparkline([]float64{5})
		if got.Line != "0,16" {
			t.Errorf("Line = %q, want a single point at mid height", got.Line)
		}
		if got.Area != "" {
			t.Errorf("Area = %q, want none: one point encloses nothing", got.Area)
		}
	})

	t.Run("a flat series draws down the middle", func(t *testing.T) {
		// Every point being equal is not every point being zero, and a line
		// pinned to the floor would say the second.
		got := Sparkline([]float64{4, 4, 4})
		if got.Line != "0,16 50,16 100,16" {
			t.Errorf("Line = %q, want a level line at mid height", got.Line)
		}
		if got.Low != "4" || got.High != "4" {
			t.Errorf("extent = %s..%s, want 4..4", got.Low, got.High)
		}
	})

	t.Run("the highest point is at the top", func(t *testing.T) {
		// SVG measures down, so the largest value is the smallest y.
		got := Sparkline([]float64{0, 10})
		if got.Line != "0,32 100,0" {
			t.Errorf("Line = %q, want the high point at y=0", got.Line)
		}
	})

	t.Run("the area closes along the baseline", func(t *testing.T) {
		got := Sparkline([]float64{0, 10})
		if !strings.HasSuffix(got.Area, "L100,32 L0,32 Z") {
			t.Errorf("Area = %q, want it closed along the bottom", got.Area)
		}
	})

	t.Run("a long series stays inside the box", func(t *testing.T) {
		series := make([]float64, 400)
		for i := range series {
			series[i] = float64(i)
		}
		got := Sparkline(series)
		if got.Points != 400 {
			t.Errorf("Points = %d, want all 400 drawn rather than truncated", got.Points)
		}
		if !strings.HasPrefix(got.Line, "0,32 ") || !strings.HasSuffix(got.Line, " 100,0") {
			t.Errorf("Line runs %.20q..%.20q, want it spanning the full box",
				got.Line, got.Line[len(got.Line)-20:])
		}
	})
}

// Every tone config accepts has to reach a colour, or a config that loads draws
// a bar klyft never styled.
func TestEveryToneFillsATrack(t *testing.T) {
	seen := map[string]bool{}
	for _, tone := range []string{"good", "warn", "bad", "neutral"} {
		seen[FillClassFor(tone)] = true
	}
	if len(seen) != 4 {
		t.Errorf("four tones produced %d distinct fills: %v", len(seen), seen)
	}
	// An unknown tone is the primary fill rather than a guess at meaning.
	if got := FillClassFor("mauve"); got != FillDefault {
		t.Errorf("FillClassFor(unknown) = %q, want the default", got)
	}
}
