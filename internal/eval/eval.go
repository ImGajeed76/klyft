package eval

import (
	"fmt"
	"math"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/expr-lang/expr/vm"
)

// Scope is the set of names an expression can read.
type Scope map[string]any

// Eval evaluates the template against a scope.
//
// A template that is exactly one expression returns that expression's value
// with its type intact, which is what lets a config write `full = "{{ x }}"` and
// have a boolean arrive at the upstream. Anything mixing text and expressions
// returns a string, because that is the only thing a mix can mean.
func (t *Template) Eval(scope Scope) (any, error) {
	if t.single {
		return run(t.parts[0].program, scope)
	}

	var b strings.Builder
	for _, p := range t.parts {
		if p.program == nil {
			b.WriteString(p.literal)
			continue
		}
		v, err := run(p.program, scope)
		if err != nil {
			return nil, err
		}
		b.WriteString(Stringify(v))
	}
	return b.String(), nil
}

// EvalString evaluates the template and renders the result as text.
func (t *Template) EvalString(scope Scope) (string, error) {
	v, err := t.Eval(scope)
	if err != nil {
		return "", err
	}
	return Stringify(v), nil
}

// EvalURL renders the template as a URL, escaping expression results so a value
// cannot leave the slot the author wrote it into: /projects/{{ project }}/log
// with project "../../../access/users" must not address /access/users.
//
// A path segment and a query value have different reserved characters, hence the
// split at the author's ?. A single expression is left alone: that is the author
// handing over a whole URL, which is what following an API's next-page link needs.
func (t *Template) EvalURL(scope Scope) (string, error) {
	if t.single {
		return t.EvalString(scope)
	}

	var b strings.Builder
	inQuery := false

	for _, p := range t.parts {
		if p.program == nil {
			b.WriteString(p.literal)
			// Only the author's ? opens the query: an expression's ? is escaped.
			if strings.Contains(p.literal, "?") {
				inQuery = true
			}
			continue
		}

		v, err := run(p.program, scope)
		if err != nil {
			return "", err
		}
		text := Stringify(v)
		if inQuery {
			b.WriteString(url.QueryEscape(text))
			continue
		}
		// Escaping cannot help here: %2E decodes back to a dot, and a server
		// that resolves ".." addresses a different endpoint than the author
		// wrote. An empty one drops the segment on any slash-merging proxy.
		switch text {
		case "", ".", "..":
			return "", fmt.Errorf("%q is not a path segment", text)
		}
		b.WriteString(url.PathEscape(text))
	}
	return b.String(), nil
}

// EvalBool evaluates the template as a condition.
//
// Used for visible, disabled, until, success and the like. A nil or absent
// result is false rather than an error, because the evaluation chain always runs
// end to end and a condition reading a value that has not been produced yet is
// ordinary, not exceptional.
func (t *Template) EvalBool(scope Scope) (bool, error) {
	v, err := t.Eval(scope)
	if err != nil {
		return false, err
	}
	return Truthy(v), nil
}

// run executes one compiled expression.
func run(p *program, scope Scope) (any, error) {
	out, err := vm.Run(p.compiled, map[string]any(scope))
	if err != nil {
		return nil, fmt.Errorf("evaluating %q: %w", p.src, err)
	}
	return out, nil
}

// Truthy decides whether a value counts as true in a condition.
//
// Deliberately narrow. A bool is itself; nil is false; everything else is true
// if it is non-empty. There is no numeric or string coercion beyond emptiness,
// because "0" and "false" as strings are exactly the cases where a clever
// coercion rule surprises somebody.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	default:
		return true
	}
}

// List reports the items of anything an expression handed back that is a list.
//
// A decoded body gives []any, but expr's own builtins do not: split returns
// []string, and a config reading `{{ split(x, ',') }}` is reading a list of
// scalars by every description klyft gives. Asserting []any silently drew no
// rows and no options for exactly those.
func List(v any) ([]any, bool) {
	if items, ok := v.([]any); ok {
		return items, true
	}

	value := reflect.ValueOf(v)
	if !value.IsValid() || value.Kind() != reflect.Slice && value.Kind() != reflect.Array {
		return nil, false
	}

	out := make([]any, value.Len())
	for i := range out {
		out[i] = value.Index(i).Interface()
	}
	return out, true
}

// Number coerces what an expression produced into a float, reporting whether it
// was a number at all.
//
// A string is not, however numeric it looks. expr has float() for a config that
// knows its API returns "42", and klyft reading "12 GB" as twelve would be the
// value vocabulary it deliberately does not have. NaN and infinity are refused
// too: they are arithmetic that went wrong, and every caller here is about to
// turn the result into a length.
func Number(v any) (float64, bool) {
	value := reflect.ValueOf(v)
	if !value.IsValid() {
		return 0, false
	}

	var out float64
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		out = float64(value.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		out = float64(value.Uint())
	case reflect.Float32, reflect.Float64:
		out = value.Float()
	default:
		return 0, false
	}
	if math.IsNaN(out) || math.IsInf(out, 0) {
		return 0, false
	}
	return out, true
}

// Stringify renders a value as text for display or for a URL.
//
// Floats that hold whole numbers render without a decimal point, because JSON
// decoding turns every number into a float64 and a path built from one would
// otherwise read /deployments/9001.000000.
func Stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}
