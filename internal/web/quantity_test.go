package web

import (
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
)

// The cases a quantity widget is actually broken by are the ones at the edges
// of its data, so they are the ones pinned here.
func TestATrackNeverLeavesItsOwnBox(t *testing.T) {
	for _, tc := range []struct {
		name         string
		value, scale float64
		want         string
	}{
		{"empty", 0, 100, "translateX(-100%)"},
		{"part way", 72, 100, "translateX(-28%)"},
		// Never "-0%", which is legal CSS and still looks like a mistake.
		{"exactly full", 100, 100, FullTrack},
		// klyft cannot know whether this is a bug or deliberate overcommit, so
		// the bar fills and the number beside it still says 110.
		{"past the scale", 110, 100, FullTrack},
		{"negative value", -20, 100, "translateX(-100%)"},
		// Nothing is a fraction of nothing, and a negative scale is a config
		// mistake rather than a mirror.
		{"scale of zero", 40, 0, "translateX(-100%)"},
		{"negative scale", 40, -100, "translateX(-100%)"},
		// Geometry is rounded to two decimals; the number printed beside it is
		// not, since that one is what the API actually said.
		{"fractional", 1, 3, "translateX(-66.67%)"},
		// Rounding the percentage alone left 100 - 90.04 = 9.959999999999994 in
		// the markup, which the unit tests missed and the rendered page did not.
		{"error from the subtraction", 461, 512, "translateX(-9.96%)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := string(Track(tc.value, tc.scale, "", "Disk").Fill)
			want := "transform:" + tc.want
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

// spark draws a series of bare numbers, which is the case with no per-point
// label. What row_name adds is covered separately.
func spark(values ...float64) *SparkView {
	if values == nil {
		return Sparkline(nil, nil, nil)
	}
	points := make([]SparkDatum, len(values))
	for i, v := range values {
		points[i] = SparkDatum{Value: v}
	}
	return Sparkline(points, nil, nil)
}

func TestSparklineHandlesTheSeriesThatBreakIt(t *testing.T) {
	t.Run("no points draws nothing at all", func(t *testing.T) {
		if got := spark(); got != nil {
			t.Errorf("an empty series produced %+v, want nil so the empty state shows", got)
		}
	})

	t.Run("one point has no line to close", func(t *testing.T) {
		got := spark(5)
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
		got := spark(4, 4, 4)
		if got.Line != "0,16 50,16 100,16" {
			t.Errorf("Line = %q, want a level line at mid height", got.Line)
		}
		if got.Low != "4" || got.High != "4" {
			t.Errorf("extent = %s..%s, want 4..4", got.Low, got.High)
		}
	})

	t.Run("the highest point is at the top", func(t *testing.T) {
		// SVG measures down, so the largest value is the smallest y.
		got := spark(0, 10)
		if got.Line != "0,32 100,0" {
			t.Errorf("Line = %q, want the high point at y=0", got.Line)
		}
	})

	t.Run("the area closes along the baseline", func(t *testing.T) {
		got := spark(0, 10)
		if !strings.HasSuffix(got.Area, "L100,32 L0,32 Z") {
			t.Errorf("Area = %q, want it closed along the bottom", got.Area)
		}
	})

	t.Run("a long series stays inside the box", func(t *testing.T) {
		series := make([]float64, 400)
		for i := range series {
			series[i] = float64(i)
		}
		got := spark(series...)
		if got.Points != 400 {
			t.Errorf("Points = %d, want all 400 drawn rather than truncated", got.Points)
		}
		// Every point is drawn; only the hover goes, because a band 0.25% wide
		// is not something a person can point at.
		if !got.Crowded || len(got.Hover) != 0 {
			t.Errorf("400 points produced %d hover bands, want none and Crowded set", len(got.Hover))
		}
		if !strings.HasPrefix(got.Line, "0,32 ") || !strings.HasSuffix(got.Line, " 100,0") {
			t.Errorf("Line runs %.20q..%.20q, want it spanning the full box",
				got.Line, got.Line[len(got.Line)-20:])
		}
	})
}

// Hover is CSS only, so every part of it has to be decided here: the server
// gets one chance to place the bands and no way to correct itself afterwards.
func TestHoverBandsCoverThePlotAndStayInside(t *testing.T) {
	got := Sparkline([]SparkDatum{
		{Value: 10, Label: "3h ago"},
		{Value: 20, Label: "2h ago"},
		{Value: 30, Label: "1h ago"},
	}, nil, nil)

	if len(got.Hover) != 3 {
		t.Fatalf("got %d bands for 3 points", len(got.Hover))
	}
	// Centred on their points and half that wide each side, so the bands meet
	// and no pixel of the plot belongs to nothing.
	if got.BandWidth != "50%" {
		t.Errorf("BandWidth = %q, want 50%% so three bands meet", got.BandWidth)
	}
	if got.Hover[0].Left != "0%" || got.Hover[2].Left != "100%" {
		t.Errorf("bands run %s..%s, want 0%%..100%%", got.Hover[0].Left, got.Hover[2].Left)
	}

	// A tooltip centred on the first or last point would hang half outside the
	// card, so the ends anchor to their own side. The rising series also puts
	// the last point at the top, where there is no room above it either.
	for i, want := range []string{
		TooltipStart + " " + TooltipAbove,
		TooltipMid + " " + TooltipAbove,
		TooltipEnd + " " + TooltipBelow,
	} {
		if got.Hover[i].Anchor != want {
			t.Errorf("point %d anchors %q, want %q", i, got.Hover[i].Anchor, want)
		}
	}

	// The dot sits on the line, so its offset is the point's height in the plot
	// rather than in the SVG's own stretched coordinates.
	if got.Hover[2].Top != "0%" {
		t.Errorf("the highest point's dot sits at %s, want the top", got.Hover[2].Top)
	}
	if got.Hover[0].Top != "100%" {
		t.Errorf("the lowest point's dot sits at %s, want the bottom", got.Hover[0].Top)
	}

	// klyft cannot know what a series index means, so the config names it.
	if got.Hover[1].Label != "2h ago" || got.Hover[1].Value != "20" {
		t.Errorf("tooltip reads %q / %q, want the config's own name and the value",
			got.Hover[1].Label, got.Hover[1].Value)
	}
}

// A declared frame is the config correcting klyft, so it has to win over the
// data's own range, and it must not let the line leave the box when it does.
func TestADeclaredRangeWinsOverTheData(t *testing.T) {
	points := []SparkDatum{{Value: 10}, {Value: 20}}
	pin := func(v float64) *float64 { return &v }

	// Left alone, the two points fill the height.
	if got := Sparkline(points, nil, nil); got.Line != "0,32 100,0" {
		t.Errorf("unpinned Line = %q, want the data's own extent", got.Line)
	}

	// Framed 0..100, the same two points sit low in the box, which is the whole
	// reason to declare a frame: a busy service and an idle one now compare.
	got := Sparkline(points, pin(0), pin(100))
	if got.Line != "0,28.8 100,25.6" {
		t.Errorf("pinned Line = %q, want both points low in a 0..100 frame", got.Line)
	}
	if got.Low != "0" || got.High != "100" {
		t.Errorf("axis reads %s..%s, want the declared frame", got.Low, got.High)
	}

	// A reading outside the frame sits on the edge. The shape stays in the box,
	// the same as a value past a track's max.
	outside := Sparkline([]SparkDatum{{Value: -50}, {Value: 500}}, pin(0), pin(100))
	if outside.Line != "0,32 100,0" {
		t.Errorf("out-of-frame Line = %q, want both clamped to the edges", outside.Line)
	}

	// One end alone is enough. The other stays with the data.
	if got := Sparkline(points, pin(0), nil); got.Low != "0" || got.High != "20" {
		t.Errorf("half-pinned axis reads %s..%s, want 0..20", got.Low, got.High)
	}
}

// Every tone config accepts has to reach a colour, or a config that loads draws
// a bar klyft never styled.
func TestEveryToneFillsATrack(t *testing.T) {
	// Ranging config.Tones, not a copy of it. A copy passes while a tone the
	// loader accepts reaches no case here and draws as the default, which is
	// exactly what a hardcoded list here would have hidden.
	seen := map[string]bool{}
	for _, tone := range config.Tones {
		if !config.IsTone(tone) {
			t.Errorf("config.Tones holds %q, which config.IsTone rejects", tone)
		}
		seen[FillClassFor(tone)] = true
	}
	// One distinct fill per tone, counted against the list rather than against
	// a number written here. A tone with no case of its own falls to the
	// default, which neutral already holds, so the count stops matching and
	// this fails. A literal 4 would have sat there and passed.
	if len(seen) != len(config.Tones) {
		t.Errorf("%d tones produced %d distinct fills: %v", len(config.Tones), len(seen), seen)
	}
	// An unknown tone is the primary fill rather than a guess at meaning.
	if got := FillClassFor("mauve"); got != FillDefault {
		t.Errorf("FillClassFor(unknown) = %q, want the default", got)
	}
}
