package web

import (
	"html/template"

	"github.com/ImGajeed76/klyft/internal/config"
)

// Badge classes, matching the component layer in app.src.css.
const (
	BadgeGood = "k-badge-good"
	BadgeWarn = "k-badge-warn"
	BadgeBad  = "k-badge-bad"
	// Empty on purpose: the base badge is already the neutral one, so an idle
	// badge adds no class rather than adding one that does nothing.
	BadgeIdle = ""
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
// use the available dashboard width, which excludes the sidebar.
//
// Spelled out rather than built: Tailwind scans source for literals, so a
// computed class name never reaches the stylesheet.
func (w WidgetView) SpanClass() template.HTMLAttr {
	classes := [...]string{
		"@3xl:col-span-1", "@3xl:col-span-2", "@3xl:col-span-3", "@3xl:col-span-4",
		"@3xl:col-span-5", "@3xl:col-span-6", "@3xl:col-span-7", "@3xl:col-span-8",
		"@3xl:col-span-9", "@3xl:col-span-10", "@3xl:col-span-11", "@3xl:col-span-12",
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
// Every tone config accepts is named here, so one it does not draw fails a test
// rather than rendering grey. An unrecognised tone, including the empty one,
// draws neutral: a badge saying nothing beats one coloured by a guess.
func BadgeClassFor(tone string) string {
	switch tone {
	case config.ToneGood:
		return BadgeGood
	case config.ToneWarn:
		return BadgeWarn
	case config.ToneBad:
		return BadgeBad
	case config.ToneNeutral:
		return BadgeIdle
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
