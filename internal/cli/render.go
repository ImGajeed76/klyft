// Package cli renders klyft's terminal output.
//
// klyft's config is its entire product, so a diagnostic is a primary interface
// rather than debug spew. This package exists so that output is composed
// deliberately, in one place, instead of accumulating fmt.Printf calls with
// inconsistent shapes.
package cli

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/ImGajeed76/klyft/internal/config"
)

// Symbols carrying status. Chosen to stay legible without colour, because output
// gets piped into files and pasted into issues where colour does not survive.
const (
	symError   = "✗"
	symWarning = "!"
	symOK      = "✓"
	symHint    = "→"
)

// Reporter writes klyft's terminal output.
//
// Colour is applied through a colorprofile writer, which downgrades to plain
// text when the destination is not a terminal or NO_COLOR is set, so nothing
// here has to check for that.
type Reporter struct {
	w io.Writer

	brand   lipgloss.Style
	title   lipgloss.Style
	path    lipgloss.Style
	dim     lipgloss.Style
	errorer lipgloss.Style
	warner  lipgloss.Style
	okayer  lipgloss.Style
	hinter  lipgloss.Style
	summary lipgloss.Style
}

// NewReporter builds a reporter writing to w.
func NewReporter(w io.Writer) *Reporter {
	return &Reporter{
		w:       colorprofile.NewWriter(w, os.Environ()),
		brand:   lipgloss.NewStyle().Foreground(lipgloss.Color("117")).Bold(true),
		title:   lipgloss.NewStyle().Bold(true),
		path:    lipgloss.NewStyle().Bold(true),
		dim:     lipgloss.NewStyle().Foreground(lipgloss.Color("245")),
		errorer: lipgloss.NewStyle().Foreground(lipgloss.Color("203")),
		warner:  lipgloss.NewStyle().Foreground(lipgloss.Color("221")),
		okayer:  lipgloss.NewStyle().Foreground(lipgloss.Color("114")),
		hinter:  lipgloss.NewStyle().Foreground(lipgloss.Color("117")),
		summary: lipgloss.NewStyle().Bold(true),
	}
}

// NewStdoutReporter builds a reporter writing to standard output.
func NewStdoutReporter() *Reporter { return NewReporter(os.Stdout) }

// print writes to the destination, discarding write errors.
//
// Terminal output that fails has nowhere to report the failure, and a klyft
// whose stdout is a closed pipe has bigger problems than a missed byte.
func (r *Reporter) print(s string) {
	//nolint:errcheck,gosec // nowhere to report a failure to write output
	io.WriteString(r.w, s)
}

func (r *Reporter) printf(format string, args ...any) {
	r.print(fmt.Sprintf(format, args...))
}

// banner is klyft's wordmark.
const banner = `    __   __      ______
   / /__/ /_  __/ __/ /_
  / //_/ / / / / /_/ __/
 / ,< / / /_/ / __/ /_
/_/|_/_/\__, /_/  \__/
       /____/`

// Banner prints the wordmark.
//
// Only on commands a person runs deliberately and once: starting the server,
// help, version. Not on verify or apply, which get run in loops and in CI where
// a banner every time is noise rather than character.
func (r *Reporter) Banner() {
	r.print("\n")
	for line := range strings.SplitSeq(banner, "\n") {
		r.printf("  %s\n", r.brand.Render(line))
	}
	r.print("\n")
}

// Header opens a command's output with what it is doing and to what.
func (r *Reporter) Header(command, target string) {
	r.printf("\n  %s  %s\n\n", r.title.Render("klyft "+command), r.dim.Render(target))
}

// FileStatus prints one line of the per-file summary table.
//
// count is rendered only when positive, so a single file and a directory of
// thirty read the same way.
func (r *Reporter) FileStatus(name string, count int, errs, warns int) {
	const nameWidth = 44

	label := r.path.Render(name)
	pad := nameWidth - lipgloss.Width(name)
	if pad < 1 {
		pad = 1
	}

	countText := ""
	if count > 0 {
		countText = plural(count, "file")
	}

	r.printf("  %s%s%s  %s\n",
		label,
		strings.Repeat(" ", pad),
		r.dim.Render(fmt.Sprintf("%-10s", countText)),
		r.status(errs, warns),
	)
}

// status renders the right-hand column of the summary table.
func (r *Reporter) status(errs, warns int) string {
	switch {
	case errs > 0:
		return r.errorer.Render(symError + " " + plural(errs, "error"))
	case warns > 0:
		return r.warner.Render(symWarning + " " + plural(warns, "warning"))
	default:
		return r.okayer.Render(symOK + " ok")
	}
}

// Diagnostics prints every diagnostic in full, grouped and located.
func (r *Reporter) Diagnostics(ds config.Diagnostics) {
	if len(ds) == 0 {
		return
	}

	r.print("\n")
	for _, d := range ds.Sorted() {
		r.diagnostic(d)
	}
}

// diagnostic prints one problem: where, what, why, and the fix.
func (r *Reporter) diagnostic(d config.Diagnostic) {
	marker, style := r.markerFor(d.Severity)

	r.printf("  %s %s\n", style.Render(marker), r.path.Render(r.location(d)))
	r.printf("    %s\n", d.Summary)

	if d.Detail != "" {
		r.print("\n")
		for line := range strings.SplitSeq(d.Detail, "\n") {
			r.printf("      %s\n", r.dim.Render(line))
		}
	}

	if d.Hint != "" {
		r.printf("\n    %s %s\n", r.hinter.Render(symHint), r.hinter.Render(d.Hint))
	}

	r.print("\n")
}

func (r *Reporter) markerFor(s config.Severity) (string, lipgloss.Style) {
	switch s {
	case config.SeverityError:
		return symError, r.errorer
	case config.SeverityWarning:
		return symWarning, r.warner
	default:
		return symWarning, r.warner
	}
}

// location names where a diagnostic lives, supplying the wording for the case
// where it belongs to no file at all.
func (r *Reporter) location(d config.Diagnostic) string {
	if loc := d.Location(); loc != "" {
		return loc
	}
	return "config"
}

// Summary closes the output with the totals.
func (r *Reporter) Summary(files int, ds config.Diagnostics) {
	errs, warns := ds.Counts()

	parts := []string{r.dim.Render(plural(files, "file"))}
	switch {
	case errs > 0:
		parts = append(parts, r.errorer.Render(plural(errs, "error")))
	default:
		parts = append(parts, r.okayer.Render("0 errors"))
	}
	if warns > 0 {
		parts = append(parts, r.warner.Render(plural(warns, "warning")))
	}

	r.printf("  %s\n\n", r.summary.Render(strings.Join(parts, r.dim.Render(", "))))
}

// Scope prints the set of variable names available at a point, which is the
// thing a wiring error is almost always about.
func (r *Reporter) Scope(label string, names []string) {
	sorted := make([]string, len(names))
	copy(sorted, names)
	sort.Strings(sorted)

	if len(sorted) == 0 {
		r.printf("      %s %s\n", r.dim.Render(label), r.dim.Render("(nothing)"))
		return
	}
	r.printf("      %s %s\n", r.dim.Render(label), strings.Join(sorted, "  "))
}

// Line prints a plain line at the standard indent.
func (r *Reporter) Line(s string) { r.printf("  %s\n", s) }

// Link renders a URL as an OSC 8 hyperlink, so terminals that support it make
// it clickable and the rest simply show the address.
func Link(url string) string {
	return "\x1b]8;;" + url + "\x1b\\" + url + "\x1b]8;;\x1b\\"
}

// Blank prints an empty line.
func (r *Reporter) Blank() { r.print("\n") }

// Errorf prints a top-level failure that is not tied to a config file, such as
// a missing directory.
func (r *Reporter) Errorf(format string, args ...any) {
	r.printf("\n  %s %s\n\n",
		r.errorer.Render(symError),
		fmt.Sprintf(format, args...),
	)
}

// plural renders a count with its noun. Written out because "1 files" in a
// tool's primary output reads as carelessness.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
