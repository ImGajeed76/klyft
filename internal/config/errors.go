package config

import (
	"fmt"
	"sort"
	"strings"
)

// Severity distinguishes a problem that stops a config from loading from one
// that is legal but usually a mistake.
type Severity int

const (
	// SeverityError means the config will not load.
	SeverityError Severity = iota
	// SeverityWarning means the config loads, but something looks wrong.
	SeverityWarning
)

func (s Severity) String() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	default:
		return "unknown"
	}
}

// Diagnostic is one problem found in the config, located precisely enough that
// the reader can go fix it without guessing.
//
// klyft's config is the whole product, so a diagnostic is a primary user
// interface, not an internal detail. Every field here exists to answer a
// question the reader would otherwise have to ask: where is it, what is wrong,
// and what do I do about it.
type Diagnostic struct {
	// Severity decides whether this stops the load.
	Severity Severity
	// File is the config file the problem is in, relative to the config root.
	File string
	// Line is the 1-indexed line, or 0 when the problem is not tied to one.
	Line int
	// Summary states the problem in one sentence.
	Summary string
	// Detail optionally expands on the summary, over several lines.
	Detail string
	// Hint optionally names the fix.
	Hint string
}

func (d Diagnostic) String() string {
	var b strings.Builder

	b.WriteString(d.location())
	b.WriteString("\n  ")
	b.WriteString(d.Summary)

	if d.Detail != "" {
		b.WriteString("\n\n")
		for line := range strings.SplitSeq(d.Detail, "\n") {
			b.WriteString("  ")
			b.WriteString(line)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	if d.Hint != "" {
		if d.Detail == "" {
			b.WriteString("\n\n")
		}
		b.WriteString("  ")
		b.WriteString(d.Hint)
		b.WriteString("\n")
	}

	return b.String()
}

func (d Diagnostic) location() string {
	switch {
	case d.File == "":
		return d.Severity.String()
	case d.Line > 0:
		return fmt.Sprintf("%s:%d", d.File, d.Line)
	default:
		return d.File
	}
}

// Diagnostics is a collected set of problems.
//
// Loading gathers every problem it can rather than stopping at the first, so a
// config with five mistakes takes one round trip to fix instead of five.
type Diagnostics []Diagnostic

// Add appends a diagnostic.
func (ds *Diagnostics) Add(d Diagnostic) {
	*ds = append(*ds, d)
}

// Errorf appends an error diagnostic located at a file and line. Pass line 0
// when the problem belongs to the file as a whole.
func (ds *Diagnostics) Errorf(file string, line int, format string, args ...any) {
	ds.Add(Diagnostic{
		Severity: SeverityError,
		File:     file,
		Line:     line,
		Summary:  fmt.Sprintf(format, args...),
	})
}

// Warnf appends a warning diagnostic. A warning never stops a load; it marks
// something legal that is usually a mistake.
func (ds *Diagnostics) Warnf(file string, line int, format string, args ...any) {
	ds.Add(Diagnostic{
		Severity: SeverityWarning,
		File:     file,
		Line:     line,
		Summary:  fmt.Sprintf(format, args...),
	})
}

// HasErrors reports whether anything collected would stop the config loading.
func (ds Diagnostics) HasErrors() bool {
	for _, d := range ds {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Counts returns how many errors and warnings were collected.
func (ds Diagnostics) Counts() (errs, warns int) {
	for _, d := range ds {
		if d.Severity == SeverityError {
			errs++
		} else {
			warns++
		}
	}
	return errs, warns
}

// Sorted returns the diagnostics ordered by file then line, with errors ahead
// of warnings for the same location.
//
// Load walks files concurrently-safe in map order, so without this the output
// would shuffle between runs and defeat any attempt to diff it.
func (ds Diagnostics) Sorted() Diagnostics {
	out := make(Diagnostics, len(ds))
	copy(out, ds)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Severity < b.Severity
	})
	return out
}

// Error renders every diagnostic, so Diagnostics can be returned as an error.
func (ds Diagnostics) Error() string {
	var b strings.Builder
	for i, d := range ds.Sorted() {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(d.String())
	}

	errs, warns := ds.Counts()
	b.WriteString("\n")
	b.WriteString(plural(errs, "error"))
	if warns > 0 {
		b.WriteString(", ")
		b.WriteString(plural(warns, "warning"))
	}
	return b.String()
}

// plural renders a count with its noun, handling the singular case. Written out
// because "1 errors" in a tool's primary output reads as carelessness.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
