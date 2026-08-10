package config

import (
	"maps"
	"slices"
)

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
		order: slices.Clone(s.order),
	}
	maps.Copy(out.names, s.names)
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

// Names returns every name in scope, sorted.
func (s *Scope) Names() []string {
	return slices.Sorted(slices.Values(s.order))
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
	// BuiltinStatus is that response's HTTP status.
	//
	// Beside the body rather than inside it: `response` is the API's namespace,
	// and a name klyft writes into it would mean the status against one
	// endpoint and the API's own field against the next. Here it means one
	// thing, and it is readable when the body is an array or is not JSON.
	//
	// Named in full because `status` is the obvious name for an output, and the
	// obvious name for the thing a status endpoint returns. klyft taking it
	// would tax exactly the async configs it exists for, so klyft's own name
	// says whose status it is and leaves the short one to the author.
	BuiltinStatus = "http_status"
	// BuiltinPoll is the output of the most recent poll attempt.
	BuiltinPoll = "poll"
	// BuiltinRow is the current row inside a table widget's column.
	BuiltinRow = "row"
	// BuiltinCredential exposes configured credentials by name.
	BuiltinCredential = "credential"
	// BuiltinIndex is the position of the current row inside a table widget.
	BuiltinIndex = "index"
)

// RequestBuiltins are the ones a request's own scope holds, so an input taking
// one shadows the thing itself: `credential` overwrites the credential map and
// breaks a credential's `value` wrapper, and `response` hides the body an
// [output] reads.
//
// Not every builtin. `row` and `index` exist only inside a table's columns, so
// a request declaring either shadows nothing, and refusing them would break the
// ordinary case of a row button wiring `index = "{{ index }}"` into a request
// that declares it.
var RequestBuiltins = []string{BuiltinCredential, BuiltinResponse, BuiltinPoll, BuiltinStatus}

// ResponseBuiltins are what a finished response puts in scope. One list rather
// than the pair written out at each check, because anything that can read the
// body can read the status and the two are never available separately.
var ResponseBuiltins = []string{BuiltinResponse, BuiltinStatus}

// PollBuiltins adds the poll's own outputs to those, for the conditions that
// decide when polling stops.
var PollBuiltins = slices.Concat([]string{BuiltinPoll}, ResponseBuiltins)

// scopeSource describes where a declared name came from, for diagnostics.
// These read as sentence fragments completing "produced by ...".
const (
	fromInput   = "the input block"
	fromElement = "an element"
	fromRequest = "request"
	fromStep    = "step"
)
