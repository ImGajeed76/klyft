package config

import (
	"slices"
	"time"
)

// WidgetType names a kind of view widget.
type WidgetType string

// The widget catalog. Deliberately small: each one binds to a value or a list
// and renders it, so none of them assumes anything about the shape an arbitrary
// API returns.
//
// The three that draw a quantity are declared down to the number. The config
// says which expression is the value and which is the scale, so klyft renders a
// proportion without knowing what is being measured or what a good one is. A
// widget that picked its own scale would be klyft deciding what the number
// means, which is why max is required rather than assumed to be 100.
const (
	WidgetStat      WidgetType = "stat"
	WidgetTable     WidgetType = "table"
	WidgetText      WidgetType = "text"
	WidgetBadge     WidgetType = "badge"
	WidgetButton    WidgetType = "button"
	WidgetProgress  WidgetType = "progress"
	WidgetBar       WidgetType = "bar"
	WidgetSparkline WidgetType = "sparkline"
)

// WidgetTypes lists every valid widget type, for validation and diagnostics.
var WidgetTypes = []WidgetType{
	WidgetStat, WidgetTable, WidgetText, WidgetBadge, WidgetButton,
	WidgetProgress, WidgetBar, WidgetSparkline,
}

// The sets a widget type can belong to. One list each, because every one of
// these decides both what loading accepts and what a diagnostic offers, and a
// set spelled out twice sends an author to a type that does not read the field.
var (
	// iteratingWidgets evaluate their value once per item of source.
	iteratingWidgets = []WidgetType{WidgetBar, WidgetSparkline}

	// sourcedWidgets read a list. A table is not an iterating widget, because
	// its per-row expressions live on its columns.
	sourcedWidgets = []WidgetType{WidgetTable, WidgetBar, WidgetSparkline}

	// measuringWidgets draw a proportion, so they need a declared scale.
	measuringWidgets = []WidgetType{WidgetProgress, WidgetBar}

	// scaledWidgets accept a max. A sparkline does not need one, because a
	// range is derivable from the data it already holds, but it accepts one:
	// klyft deriving a value is different from klyft refusing to be corrected.
	scaledWidgets = []WidgetType{WidgetProgress, WidgetBar, WidgetSparkline}

	// framedWidgets accept a min. Only the one whose bottom is not zero.
	framedWidgets = []WidgetType{WidgetSparkline}

	// ColumnTypes are what a cell can draw. A column takes a widget type's name
	// but not every widget: the rest have no cell-sized rendering and would
	// silently fall back to text.
	ColumnTypes = []WidgetType{
		WidgetStat, WidgetTable, WidgetText, WidgetBadge, WidgetButton,
	}
)

// IteratesRows reports whether a widget evaluates its value once per item of
// source, which decides whether that value is scope-checked against the view or
// compiled and left to a row, the same as a table column's.
func (t WidgetType) IteratesRows() bool { return slices.Contains(iteratingWidgets, t) }

// TakesSource reports whether a widget reads a list.
func (t WidgetType) TakesSource() bool { return slices.Contains(sourcedWidgets, t) }

// MeasuresAgainstMax reports whether a widget draws a proportion, and so needs
// the scale the config declares.
func (t WidgetType) MeasuresAgainstMax() bool { return slices.Contains(measuringWidgets, t) }

// DrawsInACell reports whether a column may claim this type.
func (t WidgetType) DrawsInACell() bool { return slices.Contains(ColumnTypes, t) }

// IsValid reports whether t names a widget klyft knows how to render.
func (t WidgetType) IsValid() bool { return slices.Contains(WidgetTypes, t) }

// Action is what a button does: fire one request, or open one klyft.
//
// Anything needing several steps is a klyft, which is what stops views becoming
// a second orchestration engine.
type Action struct {
	Request string          `toml:"request"`
	Klyft   string          `toml:"klyft"`
	Input   map[string]Expr `toml:"input"`

	// Confirm is the question asked before the action fires. A mutating button
	// without one is a misclick away from damage.
	Confirm Value `toml:"confirm"`

	// Style names how the button looks, using shadcn's variant names.
	//
	// A style rather than a set of booleans, because "destructive" is one
	// appearance among several and a flag per appearance does not compose. It
	// is also the only thing that tells klyft an action is irreversible: klyft
	// has no idea what a request does, and a DELETE that clears a finished task
	// is routine where a POST that tears down an environment is not.
	Style string `toml:"style"`

	// Icon is a Lucide name drawn before the label.
	//
	// Declared, never inferred: a rotate for every request button and a trash for
	// every destructive one only makes sense if the upstream is the one klyft was
	// written against. No icon means no icon.
	Icon string `toml:"icon"`
}

// Button styles, taken from shadcn so a config author reading their docs finds
// the same words here.
const (
	StyleDefault     = "default"
	StyleSecondary   = "secondary"
	StyleDestructive = "destructive"
	StyleOutline     = "outline"
	StyleGhost       = "ghost"
	StyleLink        = "link"
)

// ButtonStyles lists every style, for validation and diagnostics.
var ButtonStyles = []string{
	StyleDefault, StyleDestructive, StyleGhost, StyleLink, StyleOutline, StyleSecondary,
}

// StyleOrDefault returns the style, defaulting to shadcn's own default.
func (a Action) StyleOrDefault() string {
	if a.Style == "" {
		return StyleDefault
	}
	return a.Style
}

// IsDestructive reports whether this action is drawn as irreversible, which is
// also what makes a confirmation compulsory.
func (a Action) IsDestructive() bool { return a.Style == StyleDestructive }

// IsSet reports whether this action names a destination.
func (a Action) IsSet() bool { return a.Request != "" || a.Klyft != "" }

// Column is one column of a table widget.
//
// A column binding to a list is data binding, not layout, which is why the
// table widget is allowed to have children while nothing else is.
type Column struct {
	Label string     `toml:"label"`
	Type  WidgetType `toml:"type"`

	// Value is evaluated per row, with the row's fields in scope.
	Value Expr `toml:"value"`

	// Mono sets the column in tabular monospace, for values people compare
	// character by character: ids, hostnames, hashes.
	//
	// Declared rather than guessed. klyft cannot tell an identifier from a word
	// by looking at it, and a heuristic that sets one column monospace and the
	// next proportional looks like a bug even when both are identifiers.
	Mono bool `toml:"mono"`

	// Tone colours a badge cell. See Widget.Tone.
	Tone Expr `toml:"tone"`

	// Action makes this column a button. A column renders as a badge by setting
	// Type, not by a separate flag, so there is one spelling per decision.
	Action

	Visible  Expr `toml:"visible"`
	Disabled Expr `toml:"disabled"`
}

// Widget is one thing displayed on a view.
type Widget struct {
	Type WidgetType `toml:"type"`

	// Span is how many of the twelve columns the widget takes, 1 to 12.
	// Widgets flow in document order and wrap when a row fills, which is the
	// same rule the rest of klyft follows: a block affects what comes after it.
	//
	// Defaults to the full width. A widget that says nothing about its size
	// getting a whole row is the readable outcome; a sliver is not.
	Span int `toml:"span"`

	// MaxHeight caps the widget as a CSS length, whatever its type. Omitted, the
	// widget is as tall as its content and the page scrolls, which hides
	// nothing. A table scrolls inside the cap; anything else is clipped by it.
	MaxHeight string `toml:"max_height"`

	Label string `toml:"label"`

	// Value is what a stat, text, or badge displays.
	Value Expr `toml:"value"`

	// Tone colours a badge. See Tones for the words it may produce.
	//
	// An expression, because which of an API's words is good is something only
	// the config knows. Unset is neutral rather than a guess, the same rule Mono
	// follows.
	Tone Expr `toml:"tone"`

	// Source is the list a table, bar or sparkline iterates.
	Source Expr `toml:"source"`

	// Min is the bottom of a sparkline's range. Only a sparkline reads it: a
	// proportion is measured from zero, so the other two have no bottom to set.
	//
	// Unset, a sparkline takes the lowest value it drew. Set, the config says
	// what the frame is, which is the point of allowing it at all: a line that
	// scaled itself and refused to be told otherwise was klyft deciding what
	// range was worth looking at.
	Min Expr `toml:"min"`

	// Max is what a progress or bar measures its value against.
	//
	// Required on both, and evaluated once against the view rather than per row,
	// so every bar in one widget shares a scale and comparing them means
	// something. Scaling to the largest value present instead would be klyft
	// deciding what the number is out of, and "78 out of the biggest one here"
	// is a different claim from "78 out of 100".
	//
	// A value past it fills the track and still prints itself: klyft cannot know
	// whether 110 of 100 is a bug or deliberate overcommit, so it shows both the
	// full bar and the number.
	Max Expr `toml:"max"`

	// RowName names the row a button acts on, for its accessible label, and is
	// evaluated per row.
	//
	// Declared, never guessed. klyft cannot tell which of your fields a person
	// would call a row by, and picking one by name would be an opinion about
	// your API. Unset means the button reads only its own label.
	RowName Expr `toml:"row_name"`

	Column []Column `toml:"column"`

	// Action makes this widget a button.
	Action

	Visible  Expr `toml:"visible"`
	Disabled Expr `toml:"disabled"`

	// Empty is shown in place of the widget when its data is missing or empty,
	// so an empty state is authored rather than blank.
	Empty Value `toml:"empty"`
}

// The tones a badge may ask for.
//
// klyft owns exactly these, because they are the only status colours in the
// design system. Which of an API's words maps to which is the config's
// business, so `neutral` is a word rather than only the absence of one: a
// config saying "this has no colour" should be able to say so.
const (
	ToneGood    = "good"
	ToneWarn    = "warn"
	ToneBad     = "bad"
	ToneNeutral = "neutral"
)

// Tones lists every tone, for validation, diagnostics, and the renderer's own
// test. One list, so a tone the loader accepts cannot be one nothing draws.
var Tones = []string{ToneGood, ToneWarn, ToneBad, ToneNeutral}

// IsTone reports whether a tone is one klyft draws. The empty string counts:
// an expression that came out empty means no colour.
func IsTone(s string) bool { return s == "" || slices.Contains(Tones, s) }

// MinRefresh is the shortest refresh klyft will draw a view at.
//
// A refresh re-runs the view's whole request chain against the upstream, from
// every open tab, so anything finer is load nobody asked for. Refused at load,
// since a view over-polling is only ever found by looking at the upstream.
const MinRefresh = time.Millisecond

// Columns is how many columns a view is divided into.
//
// Fixed rather than configurable: twelve divides cleanly by 2, 3, 4 and 6.
const Columns = 12

// SpanOrDefault returns the widget's span, or the full width when it is unset.
//
// An out-of-range span is rejected at load, so this only guards a Widget that
// never went through validation.
func (w *Widget) SpanOrDefault() int {
	if w.Span <= 0 || w.Span > Columns {
		return Columns
	}
	return w.Span
}

// View shows things. It never changes anything on its own.
//
// Structurally identical to a form: an ordered sequence of requests and display
// blocks where each affects only what comes below. The difference is what
// triggers it and what it produces.
type View struct {
	ID   string `toml:"-"`
	File string `toml:"-"`

	Title string `toml:"title"`
	Icon  string `toml:"icon"`

	// Refresh re-runs the view's chain on a timer. Off when omitted, so a
	// reference view does not generate traffic forever.
	Refresh Duration `toml:"refresh"`

	Request []UseRef `toml:"request"`
	Widget  []Widget `toml:"widget"`

	// Blocks is the document order of Request and Widget entries.
	Blocks []BlockRef `toml:"-"`
}
