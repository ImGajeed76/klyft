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

// isConstant reports whether the template contains no expressions at all.
// Unexported: LiteralString is the one way to ask whether a value is written
// out in the file, and it also covers a single string literal, which this misses.
func (t *Template) isConstant() bool {
	for _, p := range t.parts {
		if p.program != nil {
			return false
		}
	}
	return true
}

// constantText returns the literal text of a constant template.
func (t *Template) constantText() string {
	var b strings.Builder
	for _, p := range t.parts {
		b.WriteString(p.literal)
	}
	return b.String()
}

// LiteralString returns the value when a template is written out in the file
// rather than computed: plain text, or a single string literal.
//
// The point is judging a value at load without evaluating it. An empty
// dependency list is not enough for that: now() reads no name and still
// answers differently every time it is called, so a check built on Deps alone
// would decide from the clock.
func (t *Template) LiteralString() (string, bool) {
	if t.isConstant() {
		return t.constantText(), true
	}
	if t.single && t.parts[0].program.isStringLiteral {
		return t.parts[0].program.literal, true
	}
	return "", false
}

// IsEmptyLiteral reports whether every part is an empty string or a literal
// nil. Both render as empty text. Computed expressions stay undecided at load.
func (t *Template) IsEmptyLiteral() bool {
	for _, p := range t.parts {
		if p.literal != "" || p.program != nil && !p.program.isEmptyLiteral {
			return false
		}
	}
	return true
}

// IsTrueLiteral recognizes an unconditional true without evaluating a
// potentially time-dependent expression before the submit chain runs.
func (t *Template) IsTrueLiteral() bool {
	return t.single && t.parts[0].program.isTrueLiteral
}

// Deps returns the names this template reads, sorted and deduplicated.
//
// Every scope check decides from this list, so a name it misses is a name
// nothing refuses.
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

	t.trimIndentation()
	t.single = len(t.parts) == 1 && t.parts[0].program != nil
	return t, nil
}

func (t *Template) trimIndentation() {
	// Only a single expression can lose the surrounding indentation.
	parts := t.parts
	if len(parts) > 1 && parts[0].program == nil && strings.TrimSpace(parts[0].literal) == "" {
		parts = parts[1:]
	}
	if last := len(parts) - 1; last > 0 && parts[last].program == nil && strings.TrimSpace(parts[last].literal) == "" {
		parts = parts[:last]
	}
	if len(parts) == 1 && parts[0].program != nil {
		t.parts = parts
	}
}
