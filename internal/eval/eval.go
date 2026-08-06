package eval

import (
	"fmt"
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

// Stringify renders a value as text for display or for a URL.
//
// Floats that hold whole numbers render without a decimal point, because JSON
// decoding turns every number into a float64 and a path built from one would
// otherwise read /nodes/panther/qemu/9001.000000.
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
