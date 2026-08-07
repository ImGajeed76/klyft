package web

import (
	"html/template"
	"strings"
	"unicode"

	"github.com/ImGajeed76/klyft/internal/config"
)

// Turning a config's word into a class. In Go rather than in a template, so the
// mapping is one testable thing and a template cannot render an unstyled
// element by misspelling a branch.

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

// BadgeClassFor maps an upstream status word onto a visual weight.
//
// klyft does not know any particular API, so this recognises the words that
// recur across them and leaves anything else neutral. Guessing wrong in the
// alarming direction would be worse than not guessing: a green-looking failure
// misleads, and a neutral unknown merely does not help.
func BadgeClassFor(value string) string {
	switch normalizeStatus(value) {
	case "running", "ok", "up", "online", "active", "healthy", "success", "succeeded", "ready", "available":
		return BadgeGood
	case "pending", "starting", "stopping", "creating", "waiting", "degraded", "warning", "unknown":
		return BadgeWarn
	case "error", "failed", "failure", "unhealthy", "down", "offline", "crashed":
		return BadgeBad
	case "stopped", "paused", "suspended", "disabled", "idle", "inactive":
		return BadgeIdle
	default:
		return BadgeIdle
	}
}

// normalizeStatus lowercases and drops whitespace, so "Running" and " RUNNING "
// match. Every space goes rather than only the surrounding ones, because a
// status word never contains a meaningful one.
func normalizeStatus(v string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, v)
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
