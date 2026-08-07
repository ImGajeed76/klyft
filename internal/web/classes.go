package web

import (
	"html/template"

	"github.com/ImGajeed76/klyft/internal/config"
)

// The tones a config may ask a badge for. klyft owns exactly these three plus
// neutral, because they are the only status colours in the design system;
// which of an API's words maps to which is the config's business.
const (
	ToneGood = "good"
	ToneWarn = "warn"
	ToneBad  = "bad"
)

// Badge classes, matching the component layer in app.src.css.
const (
	BadgeGood = "k-badge-good"
	BadgeWarn = "k-badge-warn"
	BadgeBad  = "k-badge-bad"
	BadgeIdle = "k-badge-idle"
)

// Button style classes, one per shadcn variant.
const (
	ButtonDefault     = "k-btn-primary"
	ButtonSecondary   = "k-btn-secondary"
	ButtonDestructive = "k-btn-destructive"
	ButtonOutline     = "k-btn-quiet"
	ButtonGhost       = "k-btn-ghost"
	ButtonLink        = "k-btn-link"
)

// SpanClass is the Tailwind column span for a widget.
//
// A class rather than an inline style, so the breakpoint rule rides along:
// below md every widget is full width, since 3-of-12 is a sliver on a phone.
//
// Spelled out rather than built: Tailwind scans source for literals, so a
// computed class name never reaches the stylesheet.
func (w WidgetView) SpanClass() template.HTMLAttr {
	classes := [...]string{
		"md:col-span-1", "md:col-span-2", "md:col-span-3", "md:col-span-4",
		"md:col-span-5", "md:col-span-6", "md:col-span-7", "md:col-span-8",
		"md:col-span-9", "md:col-span-10", "md:col-span-11", "md:col-span-12",
	}
	if w.Span < 1 || w.Span > len(classes) {
		w.Span = len(classes)
	}
	//nolint:gosec // G203: the class comes from the table above, never from a
	// config or upstream value. Only the index is computed.
	return template.HTMLAttr("col-span-12 " + classes[w.Span-1])
}

// BadgeClassFor maps a tone onto a visual weight.
//
// The config decides which of its API's words is good, because klyft does not
// know the API. A tone it does not recognise, including the empty one, draws
// neutral: a badge that says nothing is better than one coloured by a guess.
func BadgeClassFor(tone string) string {
	switch tone {
	case ToneGood:
		return BadgeGood
	case ToneWarn:
		return BadgeWarn
	case ToneBad:
		return BadgeBad
	default:
		return BadgeIdle
	}
}

// ButtonClassFor maps a config's style word onto a class.
//
// In Go rather than in the template, so the mapping is one testable thing and a
// template cannot quietly render an unstyled button by misspelling a branch.
// An unknown word falls back to the default, which loading has already
// rejected; this only guards a view built without validation.
func ButtonClassFor(style string) string {
	switch style {
	case config.StyleSecondary:
		return ButtonSecondary
	case config.StyleDestructive:
		return ButtonDestructive
	case config.StyleOutline:
		return ButtonOutline
	case config.StyleGhost:
		return ButtonGhost
	case config.StyleLink:
		return ButtonLink
	default:
		return ButtonDefault
	}
}
