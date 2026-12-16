package web

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"sync"
)

// Templates is the parsed template set.
//
// Parsed once and reused. Every page is rendered into a buffer first, so a
// template error produces a 500 with nothing written rather than a half-drawn
// page with a stack trace in the middle of it.
type Templates struct {
	once sync.Once
	set  *template.Template
	err  error
}

// NewTemplates builds a template set over the embedded files.
func NewTemplates() *Templates { return &Templates{} }

func (t *Templates) parsed() (*template.Template, error) {
	t.once.Do(func() {
		t.set, t.err = template.New("klyft").Funcs(funcs()).ParseFS(templateFS, "templates/*.gohtml")
	})
	return t.set, t.err
}

// funcs are the helpers templates may call.
//
// Kept few on purpose. Anything more and logic starts migrating into templates,
// where it cannot be tested and a failure takes the whole page with it.
func funcs() template.FuncMap {
	return template.FuncMap{
		"validLink": validLink,
		"asset":     AssetURL,
		"icon":      Icon,
		"mark":      Mark,
		"add":       func(a, b int) int { return a + b },
		"sub":       func(a, b int) int { return a - b },
		"toggleOn":  func() string { return ToggleOn },
	}
}

// Render writes a named template to the response.
//
// Buffering first is the point: html/template can fail partway through, and a
// page that is half markup and half error message is worse than a clean 500.
func (t *Templates) Render(w http.ResponseWriter, status int, name string, data any) error {
	set, err := t.parsed()
	if err != nil {
		http.Error(w, "template set failed to parse", http.StatusInternalServerError)
		return fmt.Errorf("parsing templates: %w", err)
	}

	var buf bytes.Buffer
	if err := set.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return fmt.Errorf("rendering %q: %w", name, err)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := buf.WriteTo(w); err != nil {
		return fmt.Errorf("writing %q: %w", name, err)
	}
	return nil
}

// Check parses the template set, so a template mistake surfaces at startup
// rather than on the first request that happens to hit it.
func (t *Templates) Check() error {
	_, err := t.parsed()
	return err
}
