package config

import "sort"

// Scope is the set of variable names available at a point in a file.
//
// klyft can compute this without running anything, which is the payoff of two
// rules working together: blocks execute strictly top to bottom, and every unit
// declares what it takes and what it produces. A wiring mistake is therefore a
// load-time error rather than something the browser discovers.
type Scope struct {
	names map[string]string // name -> where it came from, for diagnostics
	order []string
}

// NewScope builds an empty scope.
func NewScope() *Scope {
	return &Scope{names: make(map[string]string)}
}

// Clone returns an independent copy, so a branch cannot affect its parent.
func (s *Scope) Clone() *Scope {
	out := &Scope{
		names: make(map[string]string, len(s.names)),
		order: append([]string(nil), s.order...),
	}
	for k, v := range s.names {
		out.names[k] = v
	}
	return out
}

// Declare records a name as available, noting where it came from.
//
// Redeclaring is allowed and simply updates the origin: state is append-only
// within a scope, but a later block may replace a value an earlier one set.
func (s *Scope) Declare(name, origin string) {
	if _, exists := s.names[name]; !exists {
		s.order = append(s.order, name)
	}
	s.names[name] = origin
}

// Has reports whether a name is in scope.
func (s *Scope) Has(name string) bool {
	_, ok := s.names[name]
	return ok
}

// Origin returns where a name came from, for a diagnostic that can say more
// than "not found".
func (s *Scope) Origin(name string) string { return s.names[name] }

// Names returns every name in scope, sorted.
func (s *Scope) Names() []string {
	out := append([]string(nil), s.order...)
	sort.Strings(out)
	return out
}

// Len returns how many names are in scope.
func (s *Scope) Len() int { return len(s.names) }

// Builtins are names klyft supplies rather than the config producing them.
//
// Each is available only in a specific place, which is why they are listed here
// rather than declared into every scope: response only inside a request's
// output and poll wiring, poll only inside poll conditions, row inside a table
// column, and credential wherever a credential may be attached.
const (
	// BuiltinResponse is the parsed body of the request that just ran.
	BuiltinResponse = "response"
	// BuiltinPoll is the output of the most recent poll attempt.
	BuiltinPoll = "poll"
	// BuiltinRow is the current row inside a table widget's column.
	BuiltinRow = "row"
	// BuiltinCredential exposes configured credentials by name.
	BuiltinCredential = "credential"
	// BuiltinIndex is the position of the current row inside a table widget.
	BuiltinIndex = "index"
)

// scopeSource describes where a declared name came from, for diagnostics.
// These read as sentence fragments completing "produced by ...".
const (
	fromInput    = "the input block"
	fromElement  = "an element"
	fromRequest  = "request"
	fromStep     = "step"
	fromBuiltin  = "klyft"
	fromRowField = "the current row"
)
