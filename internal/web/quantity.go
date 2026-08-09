package web

import (
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"

	"github.com/ImGajeed76/klyft/internal/config"
)

// Geometry for the widgets that draw a quantity. Computed here rather than in a
// template, so what a number becomes on screen is one testable thing and a
// template only prints what it is handed.

// Track fill classes, matching the component layer in app.src.css.
const (
	FillDefault = ""
	FillGood    = "k-track-fill-good"
	FillWarn    = "k-track-fill-warn"
	FillBad     = "k-track-fill-bad"
)

// FullTrack is the fill of a track with nothing missing. Written out rather
// than as "-0%", which is legal CSS and still looks like a mistake.
const FullTrack = "translateX(0)"

// The sparkline's coordinate space. The SVG stretches to its container, so
// these are proportions rather than pixels; the stroke is told not to scale
// with them.
const (
	sparkWidth  = 100.0
	sparkHeight = 32.0
)

// FillClassFor maps a tone onto the colour a track is filled with.
//
// Every tone config accepts is named, so one klyft does not draw fails a test
// rather than rendering as the default. An unrecognised tone, including the
// empty one, leaves the fill the primary colour: klyft has no opinion about
// whether a number is good news.
func FillClassFor(tone string) string {
	switch tone {
	case config.ToneGood:
		return FillGood
	case config.ToneWarn:
		return FillWarn
	case config.ToneBad:
		return FillBad
	case config.ToneNeutral:
		return FillDefault
	default:
		return FillDefault
	}
}

// TrackView is a filled track: how it draws, and what a screen reader is told
// about it. Percent is the same number the fill expresses, because a shape is
// not information until something can read it out, and Label is what that
// number is of.
type TrackView struct {
	Fill    template.CSS
	Class   string
	Percent string
	Label   string
	// Scale is the number the value was measured against. The widget prints it
	// beside the value, because a bar at 80% next to a bare 8 does not say 8 of
	// what, and klyft was handed the other number rather than guessing it.
	Scale string
}

// Track measures a value against a scale.
//
// The indicator is a full-width block slid left by whatever is missing, which
// is how shadcn draws it, so the fill keeps its rounded end at every value.
// Clamped to the track in both directions: klyft cannot know whether 110 of 100
// is a bug or deliberate overcommit, so the bar fills and the number beside it
// still says 110.
func Track(value, scale float64, tone, label string) TrackView {
	percent := percentOf(value, scale)

	// Rounded after the subtraction, not before it: 100 - 90.04 is
	// 9.959999999999994, so rounding only the percentage puts the float error
	// straight back into the markup.
	missing := round(100 - percent)
	shift := "translateX(-" + trim(missing) + "%)"
	if missing == 0 {
		shift = FullTrack
	}

	return TrackView{
		//nolint:gosec // G203: every byte is from the number formatter above.
		Fill:    template.CSS("transform:" + shift),
		Class:   FillClassFor(tone),
		Percent: trim(percent),
		Label:   label,
		Scale:   trim(scale),
	}
}

// percentOf is value as a percentage of scale, clamped to 0..100.
//
// A scale of zero or less has no proportion to give: nothing is a fraction of
// nothing, and a negative scale is a config mistake rather than a mirror.
func percentOf(value, scale float64) float64 {
	if scale <= 0 {
		return 0
	}
	return round(min(max(value/scale*100, 0), 100))
}

// HoverLimit is the longest series that gets hover bands.
//
// Past it each band is well under a pixel wide, so pointing at one is not
// something a person can do, and the markup would be two elements per point for
// an interaction nobody can perform. The chart still draws; only the hover goes.
const HoverLimit = 96

// SparkDatum is one reading, and whatever the config calls it.
type SparkDatum struct {
	Value float64
	// Label is what row_name rendered for this point. klyft cannot know that
	// index 3 means three hours ago, so the config says or nothing does.
	Label string
}

// SparkPoint is one reading placed in the box, as percentages, so an HTML
// overlay can sit exactly on top of the SVG without sharing its stretched
// coordinate space.
type SparkPoint struct {
	Left  template.CSS
	Top   template.CSS
	Value string
	Label string
	// Anchor keeps the tooltip inside the card on both axes. A point near an
	// edge cannot centre its tooltip without half of it leaving the box, and a
	// point near the top has nothing above it to hang from.
	Anchor string
}

// Tooltip anchors, matching the component layer in app.src.css.
const (
	TooltipStart = "k-chart-tooltip-start"
	TooltipMid   = "k-chart-tooltip-mid"
	TooltipEnd   = "k-chart-tooltip-end"
	TooltipAbove = "k-chart-tooltip-above"
	TooltipBelow = "k-chart-tooltip-below"
)

// anchorFor decides which way a point's tooltip hangs, on both axes.
//
// The thresholds are where a tooltip of ordinary size starts to cross an edge.
// Fixed rather than measured, since the server cannot know the rendered text's
// width and guessing narrowly is worse than hanging one early.
func anchorFor(x, topPercent float64) string {
	horizontal := TooltipMid
	switch {
	case x < 15:
		horizontal = TooltipStart
	case x > 85:
		horizontal = TooltipEnd
	}

	vertical := TooltipAbove
	if topPercent < 35 {
		vertical = TooltipBelow
	}
	return horizontal + " " + vertical
}

// SparkView is a sparkline's finished geometry.
type SparkView struct {
	// Line is the polyline through every point.
	Line string
	// Area is the same shape closed along the bottom, drawn faintly under it.
	Area string
	// Points is how many values it drew, so a caption can say so.
	Points int
	// High, Low and Last are the values worth printing beside a shape that has
	// no axis to read them off.
	High, Low, Last string

	// Hover is one band per point, or empty for a series too long to point at.
	Hover []SparkPoint
	// BandWidth is how wide each hover band is, so the bands meet rather than
	// leaving gaps the pointer falls through.
	BandWidth template.CSS
	// Crowded reports that hover was dropped for length, so the page can say so
	// rather than leaving it looking broken.
	Crowded bool
}

// Sparkline turns a series into the two paths that draw it.
//
// Scaled to its own extent rather than to a declared maximum, which is the one
// derived value in the widget set: a line's subject is its shape over the range
// it covers, and a range is arithmetic on the data rather than a claim about
// what the data means. A flat series draws down the middle instead of at the
// bottom, since every point being equal is not every point being zero.
func Sparkline(series []SparkDatum, pinnedLow, pinnedHigh *float64) *SparkView {
	if len(series) == 0 {
		return nil
	}

	low, high := series[0].Value, series[0].Value
	for _, d := range series {
		low, high = min(low, d.Value), max(high, d.Value)
	}

	// A config that knows the frame says so, and klyft draws that frame rather
	// than the one the data happens to occupy. A reading outside it is clamped
	// to the edge, the same as a value past a track's max: the shape stays in
	// the box, and the number printed beside it is still the real one.
	if pinnedLow != nil {
		low = *pinnedLow
	}
	if pinnedHigh != nil {
		high = *pinnedHigh
	}
	if high < low {
		low, high = high, low
	}

	out := &SparkView{
		Points:  len(series),
		High:    trim(high),
		Low:     trim(low),
		Last:    trim(series[len(series)-1].Value),
		Crowded: len(series) > HoverLimit,
	}
	if !out.Crowded {
		out.Hover = make([]SparkPoint, 0, len(series))
		// Bands are centred on their point and meet in the middle, so every
		// pixel of the plot belongs to exactly one reading. A lone point owns
		// the whole width.
		//nolint:gosec // G203: from the number formatter.
		out.BandWidth = template.CSS(trim(round(sparkWidth/float64(max(len(series)-1, 1)))) + "%")
	}

	var line strings.Builder
	for i, d := range series {
		x, y := sparkX(i, len(series)), sparkY(d.Value, low, high)
		if i > 0 {
			line.WriteByte(' ')
		}
		line.WriteString(trim(x))
		line.WriteByte(',')
		line.WriteString(trim(y))

		if !out.Crowded {
			top := round(y / sparkHeight * 100)
			out.Hover = append(out.Hover, SparkPoint{
				// The SVG is stretched to its container, so a point's place in
				// it is only knowable as a proportion. That is what lets an
				// ordinary HTML overlay land on it at any width.
				//nolint:gosec // G203: both are from the number formatter.
				Left: template.CSS(trim(x) + "%"),
				//nolint:gosec // G203: as above.
				Top:    template.CSS(trim(top) + "%"),
				Value:  trim(d.Value),
				Label:  d.Label,
				Anchor: anchorFor(x, top),
			})
		}
	}
	out.Line = line.String()

	// Closed down to the baseline and back, so the fill has an underside. A
	// single point has no line to close, so it gets no area either.
	if len(series) > 1 {
		out.Area = fmt.Sprintf("M%s L%s,%s L0,%s Z",
			strings.ReplaceAll(out.Line, " ", " L"),
			trim(sparkWidth), trim(sparkHeight), trim(sparkHeight))
	}
	return out
}

// sparkX spaces points evenly across the width. A lone point sits at the left
// edge, where a one-point line starts and ends.
func sparkX(i, n int) float64 {
	if n < 2 {
		return 0
	}
	return round(float64(i) / float64(n-1) * sparkWidth)
}

// sparkY puts the highest value at the top, since SVG measures down.
//
// Clamped, because a declared frame may be narrower than the data: a reading
// outside it sits on the edge rather than outside the box.
func sparkY(v, low, high float64) float64 {
	if high == low {
		return sparkHeight / 2
	}
	return round(min(max(sparkHeight-(v-low)/(high-low)*sparkHeight, 0), sparkHeight))
}

// trim formats a number without trailing zeroes, so the markup a test reads is
// the markup a person would write.
func trim(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// round keeps geometry to two decimals. A length here is a proportion of a box
// rather than a measurement, and fourteen digits of one is noise in the markup.
//
// Only geometry. The values printed beside a shape go through trim untouched,
// because rounding what the API answered would be klyft changing the reading.
func round(v float64) float64 {
	return math.Round(v*100) / 100
}
