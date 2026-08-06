package server

import "sort"

// formValues is everything the browser posted, keyed by name.
//
// A slice per name rather than a single string, because two controls genuinely
// need different things from the same map. A toggle posts a hidden companion
// followed by the box itself and wants the last value; a multiselect posts one
// entry per chosen option and wants all of them. Collapsing to a string at
// parse time made the second impossible: only the last option ever survived,
// so a multiselect could never hold more than one value.
type formValues map[string][]string

// One returns the effective single value: the last posted.
//
// Last rather than first is the toggle rule. The hidden companion is written
// before the box, so reading the first would make every toggle read as off.
func (v formValues) One(name string) string {
	got := v[name]
	if len(got) == 0 {
		return ""
	}
	return got[len(got)-1]
}

// All returns every value posted for a name, for the controls that collect
// more than one.
func (v formValues) All(name string) []string { return v[name] }

// Has reports whether the browser posted this name at all, which is different
// from it having posted an empty value.
func (v formValues) Has(name string) bool { _, ok := v[name]; return ok }

// Set replaces every value for a name.
func (v formValues) Set(name string, vals ...string) { v[name] = vals }

// Names returns every name, sorted, so anything built from them is stable
// between renders and a diff of two pages means something.
func (v formValues) Names() []string {
	out := make([]string, 0, len(v))
	for name := range v {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
