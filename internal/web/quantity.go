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
	return TrackView{
		//nolint:gosec // G203: every byte is from the number formatter below.
		Fill:    template.CSS("transform:translateX(-" + trim(100-percent) + "%)"),
		Class:   FillClassFor(tone),
		Percent: trim(percent),
		Label:   label,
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
}

// Sparkline turns a series into the two paths that draw it.
//
// Scaled to its own extent rather than to a declared maximum, which is the one
// derived value in the widget set: a line's subject is its shape over the range
// it covers, and a range is arithmetic on the data rather than a claim about
// what the data means. A flat series draws down the middle instead of at the
// bottom, since every point being equal is not every point being zero.
func Sparkline(series []float64) *SparkView {
	if len(series) == 0 {
		return nil
	}

	low, high := series[0], series[0]
	for _, v := range series {
		low, high = min(low, v), max(high, v)
	}

	out := &SparkView{
		Points: len(series),
		High:   trim(high),
		Low:    trim(low),
		Last:   trim(series[len(series)-1]),
	}

	var line strings.Builder
	for i, v := range series {
		if i > 0 {
			line.WriteByte(' ')
		}
		line.WriteString(trim(sparkX(i, len(series))))
		line.WriteByte(',')
		line.WriteString(trim(sparkY(v, low, high)))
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
func sparkY(v, low, high float64) float64 {
	if high == low {
		return sparkHeight / 2
	}
	return round(sparkHeight - (v-low)/(high-low)*sparkHeight)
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
