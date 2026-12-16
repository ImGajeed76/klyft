// Package cli renders terminal output, including plain text for logs and CI.
package cli

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/ImGajeed76/klyft/internal/config"
)

const (
	symError   = "Error"
	symWarning = "Warning"
	symOK      = "OK"
	symHint    = "Hint"
)

// Reporter handles each stream separately. A redirected stdout should not
// change how diagnostics look on an interactive stderr.
type Reporter struct {
	w           io.Writer
	interactive bool
	width       int
}

// NewReporter detects the output device once per command.
func NewReporter(w io.Writer) *Reporter {
	writer := colorprofile.NewWriter(w, os.Environ())
	r := &Reporter{w: writer}
	if file, ok := w.(*os.File); ok && term.IsTerminal(file.Fd()) {
		r.interactive = true
		if width, _, err := term.GetSize(file.Fd()); err == nil {
			r.width = width
		}
	}
	if !r.interactive || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		writer.Profile = colorprofile.NoTTY
	}
	return r
}

// Interactive reports whether instructions for a person at a terminal apply.
func (r *Reporter) Interactive() bool { return r.interactive }

var (
	heading = lipgloss.NewStyle().Bold(true)
	syntax  = lipgloss.NewStyle().Foreground(lipgloss.Color("117"))
	muted   = lipgloss.NewStyle().Faint(true)
)

// Syntax highlights things a user can type, including full example commands.
func Syntax(text string) string { return syntax.Render(text) }

// Description uses the terminal's dim foreground on both light and dark themes.
func Description(text string) string { return muted.Render(text) }

func labelStyle(label string) lipgloss.Style {
	var color string
	switch label {
	case symError:
		color = "203"
	case symWarning:
		color = "221"
	case symOK, "Created", "Installed":
		color = "114"
	default:
		return heading
	}
	return heading.Foreground(lipgloss.Color(color))
}

func (r *Reporter) print(s string) {
	//nolint:errcheck,gosec // A closed output stream cannot report its own failure.
	io.WriteString(r.w, s)
}

// Blank separates groups of related lines.
func (r *Reporter) Blank() { r.print("\n") }

// Line prints a single indented paragraph.
func (r *Reporter) Line(s string) { r.Row("", 0, s) }

// Field aligns startup and project information in one column.
func (r *Reporter) Field(label, value string) { r.Row(label, 17, value) }

// Command leaves wrapping to the terminal so copying a long shell argument
// does not introduce newlines or indentation into a quoted directory.
func (r *Reporter) Command(label, command string) {
	r.command(label, 17, command)
}

// Suggest pairs an error with a command the user can try.
func (r *Reporter) Suggest(label, command string) {
	r.command(label, 7, command)
}

func (r *Reporter) command(label string, width int, command string) {
	command = Syntax(command)
	if r.width > 0 && width+4+lipgloss.Width(command) > r.width {
		r.print("  " + labelStyle(label).Render(label) + "\n    " + command + "\n")
		return
	}
	r.Row(label, width, command)
}

// Row indents continuations under their value. On narrow screens give the
// value its own line rather than wrapping it into a tiny column.
func (r *Reporter) Row(label string, width int, value string) {
	if label != "" {
		label = labelStyle(label).Render(label)
	}
	r.row("  ", label, width, value)
}

// Section starts a group of help entries.
func (r *Reporter) Section(title string) {
	r.Blank()
	r.Line(heading.Render(title))
}

// Entry separates the command or flag from its explanation, even in plain text.
func (r *Reporter) Entry(name string, width int, description string) {
	r.row("    ", Syntax(name), width, Description(description))
}

// Example puts the whole command on a line of its own for copying.
func (r *Reporter) Example(command string) {
	r.Plain("    " + Syntax(command))
}

func (r *Reporter) row(prefix, label string, width int, value string) {
	prefix += label
	if width > 0 {
		prefix += strings.Repeat(" ", max(width-lipgloss.Width(label)+2, 2))
	}
	indent := lipgloss.Width(prefix)
	if r.width > 0 && r.width-indent < 24 && label != "" {
		r.print(strings.TrimRight(prefix, " ") + "\n")
		prefix = "    "
		indent = 4
	}
	if r.width > indent {
		value = ansi.Wrap(value, r.width-indent, "")
	}
	r.print(prefix + strings.ReplaceAll(value, "\n", "\n"+strings.Repeat(" ", indent)) + "\n")
}

// Errorf prints an operational or usage error.
func (r *Reporter) Errorf(format string, args ...any) {
	r.Row(symError, 7, fmt.Sprintf(format, args...))
}

// Warning prints a non-fatal condition.
func (r *Reporter) Warning(msg string) { r.Row(symWarning, 7, msg) }

// FileStatus puts the status first so even a very long path can wrap.
func (r *Reporter) FileStatus(name string, errs, warns int) {
	switch {
	case errs > 0:
		r.Row(symError, 7, name)
	case warns > 0:
		r.Row(symWarning, 7, name)
	default:
		r.Row(symOK, 7, name)
	}
}

// Diagnostics prints the location, problem and available repair together.
func (r *Reporter) Diagnostics(ds config.Diagnostics) {
	for _, d := range ds.Sorted() {
		r.Blank()
		label := symError
		if d.Severity == config.SeverityWarning {
			label = symWarning
		}
		loc := d.Location()
		if loc == "" {
			loc = "config"
		}
		r.Row(label, 7, lipgloss.NewStyle().Bold(true).Render(loc))
		r.Row("", 7, d.Summary)
		if d.Detail != "" {
			r.Row("", 9, d.Detail)
		}
		if d.Hint != "" {
			r.Row(symHint, 7, d.Hint)
		}
	}
}

// Summary prints one line on success. A failed report already names its root.
func (r *Reporter) Summary(root string, files int, ds config.Diagnostics) {
	errs, warns := ds.Counts()
	text := plural(files, "file") + " checked"
	if errs > 0 {
		text += ", " + plural(errs, "error")
	} else {
		text += " in " + root
	}
	if warns > 0 {
		text += ", " + plural(warns, "warning")
	}
	if errs > 0 {
		r.Blank()
		r.Line(text)
	} else {
		r.Row(symOK, 2, text)
	}
}

// Link keeps a clickable address readable as plain text.
func Link(url string) string { return "\x1b]8;;" + url + "\x1b\\" + url + "\x1b]8;;\x1b\\" }

func plural(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return strconv.Itoa(n) + " " + noun
}

// Plain writes a single unindented line for scripting.
func (r *Reporter) Plain(s string) { r.print(s + "\n") }
