package web

import (
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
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
// Go constants the templates cannot spell because a widget picks them, and the
// run panel, which is the one place the browser builds its own DOM.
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

	data, err := os.ReadFile("classes.go")
	if err != nil {
		t.Fatalf("reading classes.go: %v", err)
	}
	out["classes.go"] = string(data)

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
