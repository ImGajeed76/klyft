package eval

import (
	"fmt"
	"maps"
	"slices"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

// envName is expr's built-in name for the scope map itself. klyft refuses it.
const envName = "$env"

// program is one compiled expression together with the names it reads.
type program struct {
	src      string
	compiled *vm.Program
	deps     []string

	// tree is kept so a caller can ask which fields of a name an expression
	// reads, which deps deliberately flattens away.
	tree ast.Node

	// literal holds the value when the whole expression is one string written
	// out in the file, so a caller can judge it without evaluating anything.
	literal   string
	isLiteral bool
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
	if slices.Contains(identifiers(tree.Node), envName) {
		return nil, fmt.Errorf(
			"in expression %q: $env is not available, name the value you want", src)
	}

	compiled, err := expr.Compile(src, expr.AllowUndefinedVariables())
	if err != nil {
		return nil, fmt.Errorf("in expression %q: %w", src, err)
	}

	prog := &program{
		src:      src,
		compiled: compiled,
		deps:     identifiers(tree.Node),
		tree:     tree.Node,
	}
	if lit, ok := tree.Node.(*ast.StringNode); ok {
		prog.literal, prog.isLiteral = lit.Value, true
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
func identifiers(node ast.Node) []string {
	out := make(map[string]bool)
	for _, name := range freeIdents(node) {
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

// fieldsOf reports the literal fields an expression reads off root, and whether
// it also reaches root some way this cannot name.
//
// Every free read of root has to be accounted for by a named member access, or
// the answer is incomplete: get(root, x), len(root) and root[key] all reach the
// whole thing while producing no name. Shadowed reads are not reads of root at
// all, so a local binding of the same name reports nothing.
//
// Only ever used to word a warning more precisely. Any scope check that decided
// from this would be deciding from an answer that is allowed to be incomplete.
func fieldsOf(node ast.Node, root string) (fields []string, unresolved bool) {
	free := freeIdents(node)

	reads := 0
	for _, name := range free {
		if name == root {
			reads++
		}
	}
	if reads == 0 {
		return nil, false
	}

	v := &memberVisitor{root: root, free: free, seen: map[string]bool{}}
	ast.Walk(&node, v)

	return sortedKeys(v.seen), v.unresolved || v.named != reads
}

type memberVisitor struct {
	root       string
	free       map[*ast.IdentifierNode]string
	seen       map[string]bool
	named      int
	unresolved bool
}

// Visit records member access on the root identifier. It satisfies ast.Visitor.
func (v *memberVisitor) Visit(node *ast.Node) {
	n, ok := (*node).(*ast.MemberNode)
	if !ok {
		return
	}
	id, ok := n.Node.(*ast.IdentifierNode)
	if !ok || id.Value != v.root {
		return
	}
	// A shadowed occurrence is not this root at all.
	if _, free := v.free[id]; !free {
		return
	}
	if name, ok := n.Property.(*ast.StringNode); ok {
		v.seen[name.Value] = true
		v.named++
		return
	}
	v.unresolved = true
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
