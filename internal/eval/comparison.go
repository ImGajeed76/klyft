package eval

import (
	"cmp"
	"math"
	"math/big"
	"reflect"

	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/vm/runtime"
)

// CompareNumbers orders two finite numbers at their original precision.
// Table sorting and Expr predicates must agree, even for adjacent API IDs.
func CompareNumbers(a, b any) (int, bool) {
	x, xOK := Number(a)
	y, yOK := Number(b)
	if !xOK || !yOK {
		return 0, false
	}
	// Float conversion preserves ordering except for ties at large magnitudes.
	if x == y && math.Abs(x) >= 1<<53 {
		return exactNumber(a, x).Cmp(exactNumber(b, y)), true
	}
	return cmp.Compare(x, y), true
}

func exactNumber(key any, number float64) *big.Float {
	v := reflect.ValueOf(key)
	switch {
	case v.CanInt():
		return new(big.Float).SetInt64(v.Int())
	case v.CanUint():
		return new(big.Float).SetUint64(v.Uint())
	default:
		return big.NewFloat(number)
	}
}

// Expr's integer operators convert both operands to int, so a uint64 can
// compare as negative. Intercept dynamic comparisons after type checking.
// The dotted name cannot collide with an identifier in authored expressions.
const compareFunction = "klyft.compare"

type comparisonVisitor struct{}

// Visit patches valid comparisons where a dynamic operand could be an API ID.
func (comparisonVisitor) Visit(node *ast.Node) {
	n, ok := (*node).(*ast.BinaryNode)
	if !ok || n.Type().Kind() != reflect.Bool {
		return
	}
	switch n.Operator {
	case "in":
		if list, ok := n.Right.(*ast.ArrayNode); ok {
			if names := stringLookup(list); names != nil {
				ast.Patch(&n.Right, &ast.ConstantNode{Value: names})
			}
		}
		// Preserve Expr's constant-time integer range check.
		if r, ok := n.Right.(*ast.BinaryNode); ok && r.Operator == ".." && n.Left.Type().Kind() == reflect.Int {
			return
		}
	case "==", "!=", "<", "<=", ">", ">=":
		if n.Left.Type().Kind() != reflect.Interface && n.Right.Type().Kind() != reflect.Interface {
			return
		}
	default:
		return
	}
	ast.Patch(node, &ast.CallNode{
		Callee:    &ast.IdentifierNode{Value: compareFunction},
		Arguments: []ast.Node{&ast.StringNode{Value: n.Operator}, n.Left, n.Right},
	})
}

// Preserve Expr's compiled lookup for literal strings. Its native map
// operator assumes a string key, but an API field can also be absent or
// have a different type. Check that key in includes before indexing.
func stringLookup(list *ast.ArrayNode) map[string]struct{} {
	names := make(map[string]struct{}, len(list.Nodes))
	for _, item := range list.Nodes {
		name, ok := item.(*ast.StringNode)
		if !ok {
			return nil
		}
		names[name.Value] = struct{}{}
	}
	return names
}

func compareValues(args ...any) (any, error) {
	op, a, b := args[0], args[1], args[2]
	if op == "in" {
		return includes(a, b), nil
	}
	a, b = comparisonOperands(a, b)
	switch op {
	case "==":
		return runtime.Equal(a, b), nil
	case "!=":
		return !runtime.Equal(a, b), nil
	case "<":
		return runtime.Less(a, b), nil
	case "<=":
		return runtime.LessOrEqual(a, b), nil
	case ">":
		return runtime.More(a, b), nil
	default:
		return runtime.MoreOrEqual(a, b), nil
	}
}

// Duration and other named numeric types have distinct semantics in Expr.
func comparisonOperands(a, b any) (any, any) {
	if scalarNumber(a) && scalarNumber(b) {
		if order, ok := CompareNumbers(a, b); ok {
			return order, 0
		}
	}
	return a, b
}

func scalarNumber(v any) bool {
	switch v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return true
	default:
		return false
	}
}

func includes(needle, collection any) bool {
	if names, ok := collection.(map[string]struct{}); ok {
		name, isString := needle.(string)
		_, found := names[name]
		return isString && found
	}
	items := reflect.ValueOf(collection)
	if !scalarNumber(needle) || (items.Kind() != reflect.Array && items.Kind() != reflect.Slice) {
		return runtime.In(needle, collection)
	}
	for i := range items.Len() {
		if runtime.Equal(comparisonOperands(needle, items.Index(i).Interface())) {
			return true
		}
	}
	return false
}
