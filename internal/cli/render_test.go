package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
)

// render captures a reporter's output as plain text.
//
// colorprofile downgrades to plain when the destination is not a terminal, so
// a buffer gives the words without the escape codes. That is deliberate: these
// tests are about what the output says, and pinning colour would break them
// every time a style is adjusted.
func render(fn func(*Reporter)) string {
	var buf bytes.Buffer
	fn(NewReporter(&buf))
	return buf.String()
}

// klyft's config is its whole product, so a diagnostic is a primary interface.
// Everything a reader needs has to survive into the output: where it is, what
// is wrong, why, and the fix.
func TestDiagnosticPrintsEveryPart(t *testing.T) {
	out := render(func(r *Reporter) {
		r.Diagnostics(config.Diagnostics{{
			Severity: config.SeverityError,
			File:     "views/deployments.toml",
			Summary:  "widget \"Deployments\" has span 20",
			Detail:   "A view is 12 columns wide, so a span runs from 1 to 12.",
			Hint:     "Omit span for the full width.",
		}})
	})

	for _, want := range []string{
		"views/deployments.toml",
		`widget "Deployments" has span 20`,
		"A view is 12 columns wide",
		"Omit span for the full width.",
		symError,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q from:\n%s", want, out)
		}
	}
}

// A diagnostic belonging to no file still has to say something in the column
// where a path goes, or the line reads as though the filename went missing.
func TestDiagnosticWithoutAFileSaysConfig(t *testing.T) {
	out := render(func(r *Reporter) {
		r.Diagnostics(config.Diagnostics{{
			Severity: config.SeverityError,
			Summary:  "no sidebar entries, so nothing is reachable",
		}})
	})

	if !strings.Contains(out, "config") {
		t.Errorf("a fileless diagnostic must still name a location:\n%s", out)
	}
}

func TestNoDiagnosticsPrintsNothing(t *testing.T) {
	if out := render(func(r *Reporter) { r.Diagnostics(nil) }); out != "" {
		t.Errorf("a clean run must be silent, got %q", out)
	}
}

// The status column is what someone scans down. An error must not read as a
// warning, and a file with both must report the worse of the two.
func TestFileStatusReportsTheWorstProblem(t *testing.T) {
	cases := []struct {
		name         string
		errs, warns  int
		want, unwant string
	}{
		{"clean", 0, 0, symOK, symError},
		{"warnings only", 0, 2, symWarning, symError},
		{"errors only", 3, 0, symError, symOK},
		{"both", 1, 1, symError, symOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := render(func(r *Reporter) {
				r.FileStatus("views/deployments.toml", tc.errs, tc.warns)
			})
			if !strings.Contains(out, tc.want) {
				t.Errorf("want %q in %q", tc.want, out)
			}
			if strings.Contains(out, tc.unwant) {
				t.Errorf("must not contain %q: %q", tc.unwant, out)
			}
		})
	}
}

// "1 files" in a tool's primary output reads as carelessness, which is the
// whole reason plural is written out rather than formatted.
func TestPlural(t *testing.T) {
	cases := map[string]string{
		"0 files":   plural(0, "file"),
		"1 file":    plural(1, "file"),
		"2 files":   plural(2, "file"),
		"1 error":   plural(1, "error"),
		"3 errors":  plural(3, "error"),
		"1 warning": plural(1, "warning"),
	}
	for want, got := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestSummaryCounts(t *testing.T) {
	ds := config.Diagnostics{
		{Severity: config.SeverityError, Summary: "a"},
		{Severity: config.SeverityError, Summary: "b"},
		{Severity: config.SeverityWarning, Summary: "c"},
	}
	out := render(func(r *Reporter) { r.Summary("/project", 12, ds) })

	for _, want := range []string{"12 files checked", "2 errors", "1 warning"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q from summary %q", want, out)
		}
	}

	// A clean run names its target, so nobody has to
	// wonder whether the check actually ran.
	clean := render(func(r *Reporter) { r.Summary("/project", 12, nil) })
	if !strings.Contains(clean, "OK  12 files checked in /project") {
		t.Errorf("a clean summary must say so: %q", clean)
	}
	if strings.Contains(clean, "warning") {
		t.Errorf("a clean summary must not mention warnings: %q", clean)
	}
}

// The OSC 8 sequence has to carry the address twice: once as the target and
// once as the text, so a terminal that does not understand the escape still
// shows something a person can copy.
func TestLinkIsClickableAndReadable(t *testing.T) {
	const url = "http://localhost:55938"
	got := Link(url)

	if strings.Count(got, url) != 2 {
		t.Errorf("the address must appear as both target and text: %q", got)
	}
	if !strings.HasPrefix(got, "\x1b]8;;"+url) {
		t.Errorf("missing the OSC 8 opener: %q", got)
	}
	if !strings.HasSuffix(got, "\x1b]8;;\x1b\\") {
		t.Errorf("an unterminated hyperlink swallows everything after it: %q", got)
	}
}

// Output gets piped into files and pasted into issues, where colour does not
// survive. The symbols have to carry the meaning on their own.
func TestSymbolsAreDistinctWithoutColour(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range []string{symError, symWarning, symOK, symHint} {
		if s == "" {
			t.Fatal("a status symbol is empty, so it says nothing without colour")
		}
		if seen[s] {
			t.Errorf("%q is used for two different meanings", s)
		}
		seen[s] = true
	}
}

func TestNarrowOutput(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		out := render(func(r *Reporter) {
			r.width = width
			r.FileStatus(strings.Repeat("long/", 24)+"view.toml", 1, 0)
			r.Field("Project directory", strings.Repeat("/a", 65))
			r.Diagnostics(config.Diagnostics{{File: "views/v.toml", Line: 8, Summary: strings.Repeat("missing value ", 12), Hint: "Use label."}})
			r.Field("Open", Link("http://127.0.0.1:55938"))
		})
		for _, line := range strings.Split(out, "\n") {
			if len(line) > width || strings.Contains(line, "\x1b") {
				t.Errorf("width %d: %q", width, line)
			}
		}
		if !strings.Contains(out, "views/v.toml:8") || !strings.Contains(out, "Hint") {
			t.Error(out)
		}
	}
}

func TestLongCommandStaysCopyable(t *testing.T) {
	cmd := "klyft apply '/srv/long path/" + strings.Repeat("directory/", 6) + "app'"
	out := render(func(r *Reporter) { r.width = 60; r.Command("Reload", cmd) })
	if !strings.Contains(out, cmd) {
		t.Fatalf("command split across lines: %q", out)
	}
}

func TestHelpStyleDistinguishesWhatToType(t *testing.T) {
	var out bytes.Buffer
	r := Reporter{w: &out}
	r.Section("Commands")
	r.Entry("demo", 8, "Try Skiff")
	r.Example("klyft demo")
	r.Suggest("Try", "klyft --help")
	text := out.String()
	for _, want := range []string{heading.Render("Commands"), Syntax("demo"), Description("Try Skiff"), Syntax("klyft demo"), heading.Render("Try"), Syntax("klyft --help")} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
}
