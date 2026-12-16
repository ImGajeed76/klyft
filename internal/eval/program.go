package eval

import (
	"fmt"
	"maps"
	"slices"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/conf"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

// envName is expr's built-in name for the scope map itself. klyft refuses it.
const envName = "$env"

// program is one compiled expression together with the names it reads.
type program struct {
	members  map[string][]string
	whole    map[string]bool
	src      string
	compiled *vm.Program
	deps     []string

	// A literal nil renders as empty text but is not a string literal.
	literal         string
	isStringLiteral bool
	isEmptyLiteral  bool
	isTrueLiteral   bool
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

	// $env is expr's own name for the whole scope map, and it compiles to an
	// opcode rather than a variable read. Every klyft check decides from the
	// dependency list, so an expression naming it would read every credential
	// while appearing to depend on one ordinary name.
	free := freeIdents(tree.Node)
	deps := identifiers(free)
	if slices.Contains(deps, envName) {
		return nil, fmt.Errorf(
			"in expression %q: $env is not available, name the value you want", src)
	}

	compiled, err := expr.Compile(src,
		expr.AllowUndefinedVariables(),
		expr.Function(compareFunction, compareValues, new(func(string, any, any) bool)),
		expr.Patch(comparisonVisitor{}),
		func(c *conf.Config) {
			// Builtins supplies types for bare identifiers. Leave Disabled
			// untouched so the parser still recognizes calls like sort(rows)
			// when the same expression also reads a value named sort.
			for _, name := range deps {
				delete(c.Builtins, name)
			}
		},
	)
	if err != nil {
		return nil, fmt.Errorf("in expression %q: %w", src, err)
	}

	members, whole := memberNames(tree.Node, free)
	prog := &program{
		members:  members,
		whole:    whole,
		src:      src,
		compiled: compiled,
		deps:     deps,
	}
	switch lit := tree.Node.(type) {
	case *ast.StringNode:
		prog.literal, prog.isStringLiteral = lit.Value, true
		prog.isEmptyLiteral = lit.Value == ""
	case *ast.NilNode:
		prog.isEmptyLiteral = true
	case *ast.BoolNode:
		prog.isTrueLiteral = lit.Value
	}
	return prog, nil
}

// identifiers collects the free variable names an expression reads.
//
// Only root identifiers are reported: `item.status` depends on `item`, since
// that is the granularity at which klyft's state changes. Builtins such as len
// and filter are not identifiers in the syntax tree, and predicate placeholders
// like the `.status` inside filter(xs, .status == "up") are pointer nodes, so
// neither shows up here.
//
// A binding covers its own body and nothing else, so `let x = x` reads the
// outer x and a read beside the binding is untouched by it. Every scope check
// trusts this list, so a name it misses is a name nothing refuses.
func identifiers(free map[*ast.IdentifierNode]string) []string {
	out := make(map[string]bool)
	for _, name := range free {
		out[name] = true
	}
	return sortedKeys(out)
}

// freeIdents is every identifier occurrence a binding does not cover, so
// `let x = x` reports the outer x and a read beside the binding is untouched.
func freeIdents(node ast.Node) map[*ast.IdentifierNode]string {
	all := collectIdents(&node)

	// Only the occurrences inside a binding's own body.
	bound := make(map[*ast.IdentifierNode]bool)
	for _, d := range collectDecls(&node) {
		for n, name := range collectIdents(&d.Expr) {
			if name == d.Name {
				bound[n] = true
			}
		}
	}

	out := make(map[*ast.IdentifierNode]string, len(all))
	for n, name := range all {
		if !bound[n] {
			out[n] = name
		}
	}
	return out
}

func collectIdents(node *ast.Node) map[*ast.IdentifierNode]string {
	v := &identVisitor{seen: make(map[*ast.IdentifierNode]string)}
	ast.Walk(node, v)
	return v.seen
}

func collectDecls(node *ast.Node) []*ast.VariableDeclaratorNode {
	v := &declVisitor{}
	ast.Walk(node, v)
	return v.found
}

type identVisitor struct {
	seen map[*ast.IdentifierNode]string
}

// Visit records identifier nodes as they are walked. It satisfies ast.Visitor.
func (v *identVisitor) Visit(node *ast.Node) {
	if n, ok := (*node).(*ast.IdentifierNode); ok {
		v.seen[n] = n.Value
	}
}

type declVisitor struct {
	found []*ast.VariableDeclaratorNode
}

// Visit records every let binding. It satisfies ast.Visitor.
func (v *declVisitor) Visit(node *ast.Node) {
	if n, ok := (*node).(*ast.VariableDeclaratorNode); ok {
		v.found = append(v.found, n)
	}
}

// sortedKeys returns a map's keys in order, so dependency lists and diagnostics
// do not shuffle between runs.
func sortedKeys(m map[string]bool) []string {
	return slices.Sorted(maps.Keys(m))
}

// A literal first lookup under a root is known without running the expression.
type memberVisitor struct {
	names map[string][]string
	free  map[*ast.IdentifierNode]string
}

// Visit records direct property reads, including literal subscripts.
func (v *memberVisitor) Visit(node *ast.Node) {
	m, ok := (*node).(*ast.MemberNode)
	if !ok {
		return
	}
	id, ok := m.Node.(*ast.IdentifierNode)
	key, literal := m.Property.(*ast.StringNode)
	if ok && literal && v.free[id] != "" {
		v.names[id.Value] = append(v.names[id.Value], key.Value)
		delete(v.free, id)
	}
}

func memberNames(n ast.Node, free map[*ast.IdentifierNode]string) (map[string][]string, map[string]bool) {
	v := &memberVisitor{names: make(map[string][]string), free: free}
	ast.Walk(&n, v)
	// Each remaining occurrence either reads the entire object or chooses a
	// field dynamically. Either can expose any of the object's fields.
	var whole map[string]bool
	if len(free) > 0 {
		whole = make(map[string]bool)
		for _, name := range free {
			whole[name] = true
		}
	}
	return v.names, whole
}

// MemberNames lists the statically named fields read from root.
func (t *Template) MemberNames(root string) []string {
	var names []string
	for _, p := range t.parts {
		if p.program != nil {
			names = append(names, p.program.members[root]...)
		}
	}
	return names
}

// ReadsWhole reports a bare or dynamic read that cannot be served by
// retaining only the root's statically named fields.
func (t *Template) ReadsWhole(root string) bool {
	return slices.ContainsFunc(t.parts, func(p part) bool {
		return p.program != nil && p.program.whole[root]
	})
}

// ReadsMember reports whether a template can read a field of root, including
// through a dynamic lookup or a reference to the entire object.
func (t *Template) ReadsMember(root, field string) bool {
	for _, p := range t.parts {
		if p.program != nil && (p.program.whole[root] || slices.Contains(p.program.members[root], field)) {
			return true
		}
	}
	return false
}
