package web

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/run"
)

// A class nothing defines is the quietest failure in the whole UI: the browser
// drops the unknown name, the element renders as plain text, and no build step,
// template parse or log line says a word. Only a check like this one catches a
// misspelt k-title.
func TestEveryKlyftClassNamedInSourceIsDefinedInTheStylesheet(t *testing.T) {
	// The built stylesheet rather than the source, because that is what the
	// browser is served. A class Tailwind dropped during the build is just as
	// missing as one nobody wrote.
	css, err := assetFS.ReadFile("assets/app.css")
	if err != nil {
		t.Fatalf("reading stylesheet: %v", err)
	}

	for name, src := range classSources(t) {
		for _, class := range klyftClasses(src) {
			if !definesClass(string(css), class) {
				t.Errorf("%s names .%s, which app.css does not define", name, class)
			}
		}
	}
}

// classSources is everywhere a k- class is written by hand: the templates, the
// script, and every Go file in this package, since a widget whose class is
// picked in Go names it there rather than in the markup.
//
// Every Go file rather than a named list: a list is a thing to keep in step, so
// a new file naming a class would go unchecked.
func classSources(t *testing.T) map[string]string {
	t.Helper()

	out := map[string]string{}

	script, err := assetFS.ReadFile("assets/app.js")
	if err != nil {
		t.Fatalf("reading app.js: %v", err)
	}
	out["assets/app.js"] = string(script)

	entries, err := fs.ReadDir(templateFS, "templates")
	if err != nil {
		t.Fatalf("listing templates: %v", err)
	}
	for _, e := range entries {
		name := path.Join("templates", e.Name())
		data, readErr := templateFS.ReadFile(name)
		if readErr != nil {
			t.Fatalf("reading %s: %v", name, readErr)
		}
		out[name] = string(data)
	}

	goFiles, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("listing Go files: %v", err)
	}
	for _, name := range goFiles {
		// A test's own fixtures are not the interface, and one naming a class
		// on purpose to check it is refused would fail this.
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, readErr := os.ReadFile(name)
		if readErr != nil {
			t.Fatalf("reading %s: %v", name, readErr)
		}
		out[name] = string(data)
	}

	return out
}

// klyftClasses collects every k- prefixed name in src.
//
// Only at a word boundary, or "dark-mode" in a comment reads as a class called
// k-mode.
func klyftClasses(src string) []string {
	var out []string
	seen := map[string]bool{}

	for i := 0; i+1 < len(src); i++ {
		if src[i] != 'k' || src[i+1] != '-' {
			continue
		}
		if i > 0 && isNameByte(src[i-1]) {
			continue
		}
		end := i
		for end < len(src) && isNameByte(src[end]) {
			end++
		}
		if class := src[i:end]; !seen[class] {
			seen[class] = true
			out = append(out, class)
		}
	}
	return out
}

// definesClass reports whether css carries a rule for exactly this class, so
// .k-btn is not satisfied by .k-btn-primary.
func definesClass(css, class string) bool {
	for rest := css; ; {
		i := strings.Index(rest, "."+class)
		if i < 0 {
			return false
		}
		rest = rest[i+len(class)+1:]
		if rest == "" || !isNameByte(rest[0]) {
			return true
		}
	}
}

func isNameByte(b byte) bool {
	return b == '-' || b == '_' ||
		(b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// The names klyft and the browser have to agree on, checked at the two ends
// nothing in Go can see: the script, which spells them by hand, and the
// template source. Why each matters is on the constants.
func TestTheScriptAndTheMarkupUseTheDeclaredNames(t *testing.T) {
	script, err := assetFS.ReadFile("assets/app.js")
	if err != nil {
		t.Fatalf("reading app.js: %v", err)
	}
	for _, want := range []string{
		"parameters." + HistoryField,
		`"` + RunStartedEvent + `"`,
		"detail." + RunFieldID,
		"detail." + RunFieldRequest,
		"detail." + RunFieldKind,
		`"` + RunsOpenCookie + `=`,
	} {
		if !strings.Contains(string(script), want) {
			t.Errorf("app.js does not use %s", want)
		}
	}

	markup, err := templateFS.ReadFile("templates/layout.gohtml")
	if err != nil {
		t.Fatalf("reading layout.gohtml: %v", err)
	}
	for _, field := range []string{HistoryField, OpenField} {
		if want := `name="` + field + `"`; !strings.Contains(string(markup), want) {
			t.Errorf("the panel markup has no %s", want)
		}
	}

	if want := `hx-post="` + RunPanelPath + `"`; !strings.Contains(string(markup), want) {
		t.Errorf("the panel markup has no %s, so it posts where nothing is listening", want)
	}
}

// A request that never reached klyft is recorded by the browser alone, so the
// outcome word it writes is never corrected by the server. A spelling the panel
// does not know draws in the neutral badge, and a failure would look like a run
// that did nothing.
func TestTheScriptSpellsTheOutcomeThePanelDraws(t *testing.T) {
	script, err := assetFS.ReadFile("assets/app.js")
	if err != nil {
		t.Fatalf("reading app.js: %v", err)
	}
	want := `outcome: "` + string(run.OutcomeError) + `"`
	if !strings.Contains(string(script), want) {
		t.Errorf("app.js does not record %s", want)
	}
	if BadgeClassForOutcome(string(run.OutcomeError)) == BadgeIdle {
		t.Error("the panel draws that outcome as neutral")
	}
}
