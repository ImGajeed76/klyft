// Package eval compiles and evaluates the expressions klyft's config is written
// in.
//
// There is one expression language, expr-lang, written inside {{ }} everywhere.
// Interpolation is not a separate feature: it is an expression that returns a
// value, so config authors learn one syntax rather than two.
//
// Two properties matter more than they look:
//
// Type is preserved. A value that is exactly one expression returns whatever
// that expression produced, so `full = "{{ mode == 'full' }}"` reaches an
// upstream as JSON true rather than the string "true". Only a value mixing text
// and expressions is stringified.
//
// Dependencies are derived, not declared. [Template.Deps] reports the names an
// expression actually reads, taken from its compiled syntax tree. Nothing in the
// config says depends_on, so nothing can drift out of step with what an
// expression really uses.
package eval

import (
	"errors"
	"fmt"
	"strings"
)

// Delimiters marking an expression inside a config value.
const (
	openDelim  = "{{"
	closeDelim = "}}"
)

// part is either literal text or a compiled expression.
type part struct {
	// literal is the text when program is nil.
	literal string
	// program holds the compiled expression, and src its source.
	program *program
}

// Template is a compiled config value: literal text, an expression, or a mix.
type Template struct {
	// src is the value exactly as written, for diagnostics.
	src string

	parts []part

	// single marks a template that is exactly one expression with no
	// surrounding text, which is what allows its result to keep its type.
	single bool
}

// Source returns the template as written in config.
func (t *Template) Source() string { return t.src }

// IsConstant reports whether the template contains no expressions at all.
func (t *Template) IsConstant() bool {
	for _, p := range t.parts {
		if p.program != nil {
			return false
		}
	}
	return true
}

// ConstantText returns the literal text of a constant template.
func (t *Template) ConstantText() string {
	var b strings.Builder
	for _, p := range t.parts {
		b.WriteString(p.literal)
	}
	return b.String()
}

// Deps returns the names this template reads, sorted and deduplicated.
//
// This is what makes minimal recomputation possible: when a value changes, only
// the blocks whose Deps mention it need re-running.
func (t *Template) Deps() []string {
	seen := make(map[string]bool)
	for _, p := range t.parts {
		if p.program == nil {
			continue
		}
		for _, d := range p.program.deps {
			seen[d] = true
		}
	}
	return sortedKeys(seen)
}

// Compile parses a config value into a template.
//
// An expression that opens and never closes is an error rather than silently
// becoming text, because a config author who wrote {{ meant to write an
// expression and would otherwise get no feedback at all.
func Compile(src string) (*Template, error) {
	t := &Template{src: src}

	rest := src
	for {
		before, after, found := strings.Cut(rest, openDelim)
		if !found {
			if before != "" {
				t.parts = append(t.parts, part{literal: before})
			}
			break
		}
		if before != "" {
			t.parts = append(t.parts, part{literal: before})
		}

		body, remainder, closed := strings.Cut(after, closeDelim)
		if !closed {
			return nil, fmt.Errorf("expression opens with %s but never closes: %s", openDelim, src)
		}

		body = strings.TrimSpace(body)
		if body == "" {
			return nil, errors.New("empty expression: " + openDelim + closeDelim)
		}

		prog, err := compileProgram(body)
		if err != nil {
			return nil, err
		}
		t.parts = append(t.parts, part{program: prog})

		rest = remainder
	}

	t.single = len(t.parts) == 1 && t.parts[0].program != nil
	return t, nil
}

// MustCompile is Compile for expressions built in code rather than read from
// config. It panics on failure, so a mistake surfaces at startup.
func MustCompile(src string) *Template {
	t, err := Compile(src)
	if err != nil {
		panic("eval: " + err.Error())
	}
	return t
}
