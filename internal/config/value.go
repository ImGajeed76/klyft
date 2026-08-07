package config

import (
	"fmt"
	"strings"
	"time"
)

// exprOpen and exprClose delimit an expression inside a config string.
const (
	exprOpen  = "{{"
	exprClose = "}}"
)

// Expr is an expr-lang expression exactly as written in config, delimiters and
// all. It is not parsed here; compilation happens once the scope it will be
// evaluated against is known.
type Expr string

// IsZero reports whether the expression was omitted.
func (e Expr) IsZero() bool { return strings.TrimSpace(string(e)) == "" }

// String returns the expression as written.
func (e Expr) String() string { return string(e) }

// Value is a config value that is either a literal or an expression.
//
// This distinction is load-bearing in two places. Interpolating a value into a
// request body must preserve its type, so a TOML `full = true` reaches the
// upstream as a JSON boolean rather than the string "true". And a validation
// bound may be either a constant or computed from other fields, which is what
// lets `max = "{{ node_max_cores }}"` still render a real HTML max attribute.
type Value struct {
	// Expr is set when the config wrote an expression.
	Expr Expr
	// Literal is set when the config wrote a plain TOML value.
	Literal any
}

// IsExpr reports whether this value must be evaluated before use.
func (v Value) IsExpr() bool { return !v.Expr.IsZero() }

// IsZero reports whether the value was omitted entirely.
func (v Value) IsZero() bool { return v.Expr.IsZero() && v.Literal == nil }

// UnmarshalTOML accepts either a plain TOML value or a string containing an
// expression.
//
// A string is treated as an expression only when it contains the delimiters.
// That keeps ordinary strings ordinary: a label reading "Guest name" is text,
// not a program, and nothing about it needs escaping.
func (v *Value) UnmarshalTOML(data any) error {
	s, ok := data.(string)
	if ok && strings.Contains(s, exprOpen) {
		if !strings.Contains(s, exprClose) {
			return fmt.Errorf("expression %q opens with %s but never closes", s, exprOpen)
		}
		v.Expr = Expr(s)
		return nil
	}
	v.Literal = data
	return nil
}

// String renders the value for diagnostics, not for evaluation.
func (v Value) String() string {
	if v.IsExpr() {
		return string(v.Expr)
	}
	if v.Literal == nil {
		return ""
	}
	return fmt.Sprint(v.Literal)
}

// boolOr resolves an optional config boolean.
//
// A *bool is how TOML expresses three states: set true, set false, and omitted.
// Several settings need that distinction, most importantly tls_verify, where
// omitted must mean inherit rather than false.
func boolOr(v *bool, fallback bool) bool {
	if v == nil {
		return fallback
	}
	return *v
}

// Duration is a time.Duration written in config as a string such as "10s".
//
// TOML has no duration type, and Go's time.Duration does not decode from a
// string on its own.
type Duration time.Duration

// UnmarshalTOML parses a Go duration string.
func (d *Duration) UnmarshalTOML(data any) error {
	s, ok := data.(string)
	if !ok {
		return fmt.Errorf("duration must be a string such as \"10s\", got %T", data)
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	if parsed < 0 {
		return fmt.Errorf("duration %q must not be negative", s)
	}
	// A zero duration is indistinguishable from an absent one once decoded, so it
	// would quietly take the default instead of the nothing it asks for. There is
	// no field where zero means anything: a poll waits, a timeout bounds, and a
	// refresh that is off is one nobody wrote.
	if parsed == 0 {
		return fmt.Errorf("duration %q is not a value; omit the key to take the default", s)
	}
	*d = Duration(parsed)
	return nil
}

// Duration returns the value as a time.Duration.
func (d Duration) Duration() time.Duration { return time.Duration(d) }

// IsZero reports whether the duration was omitted.
func (d Duration) IsZero() bool { return d == 0 }

// Or returns the duration, or fallback when it was omitted.
func (d Duration) Or(fallback time.Duration) time.Duration {
	if d.IsZero() {
		return fallback
	}
	return time.Duration(d)
}

func (d Duration) String() string { return time.Duration(d).String() }
