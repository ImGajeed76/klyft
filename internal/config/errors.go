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
// This type carries facts, not formatting. Rendering lives in internal/cli, so
// there is one place that decides how klyft's output looks.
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

// Location renders where the problem is, omitting parts that are absent.
// An empty result means the problem belongs to no particular file.
func (d Diagnostic) Location() string {
	switch {
	case d.File == "":
		return ""
	case d.Line > 0:
		return fmt.Sprintf("%s:%d", d.File, d.Line)
	default:
		return d.File
	}
}

// Diagnostics is a collected set of problems.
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
// of warnings for the same location, so a diff of two runs shows only what
// actually changed.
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

// Error renders the diagnostics as a single terse line each, so Diagnostics can
// satisfy the error interface.
//
// Deliberately plain. The presentable rendering is internal/cli's job, and two
// implementations of one layout would drift.
func (ds Diagnostics) Error() string {
	lines := make([]string, 0, len(ds))
	for _, d := range ds.Sorted() {
		if loc := d.Location(); loc != "" {
			lines = append(lines, loc+": "+d.Summary)
			continue
		}
		lines = append(lines, d.Summary)
	}
	return strings.Join(lines, "\n")
}
