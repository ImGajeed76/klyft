package eval

import (
	"fmt"
	"sort"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

// program is one compiled expression together with the names it reads.
type program struct {
	src      string
	compiled *vm.Program
	deps     []string
}

// compileProgram compiles an expression and works out what it depends on.
//
// The source is parsed twice, once for dependencies and once by the compiler.
// That is a load-time cost paid to avoid keeping a second, hand-maintained
// record of what each expression reads.
func compileProgram(src string) (*program, error) {
	tree, err := parser.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("in expression %q: %w", src, err)
	}

	compiled, err := expr.Compile(src, expr.AllowUndefinedVariables())
	if err != nil {
		return nil, fmt.Errorf("in expression %q: %w", src, err)
	}

	return &program{
		src:      src,
		compiled: compiled,
		deps:     identifiers(tree.Node),
	}, nil
}

// identifiers collects the free variable names an expression reads.
//
// Only root identifiers are reported: `guest.status` depends on `guest`, since
// that is the granularity at which klyft's state changes. Builtins such as len
// and filter are not identifiers in the syntax tree, and predicate placeholders
// like the `.status` inside filter(xs, .status == "up") are pointer nodes, so
// neither shows up here.
//
// A `let` binds its own name, so bound names are subtracted: reporting one
// would have verify reject a file for reading a name the expression provides
// itself. Shadowing (`let n = n`) is not tracked.
func identifiers(node ast.Node) []string {
	v := &identVisitor{
		seen:  make(map[string]bool),
		bound: make(map[string]bool),
	}
	ast.Walk(&node, v)

	for name := range v.bound {
		delete(v.seen, name)
	}
	return sortedKeys(v.seen)
}

type identVisitor struct {
	seen  map[string]bool
	bound map[string]bool
}

// Visit records identifier nodes as they are walked. It satisfies ast.Visitor.
func (v *identVisitor) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.IdentifierNode:
		v.seen[n.Value] = true
	case *ast.VariableDeclaratorNode:
		v.bound[n.Name] = true
	}
}

// sortedKeys returns a map's keys in order, so dependency lists and diagnostics
// do not shuffle between runs.
func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
