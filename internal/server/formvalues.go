package server

import (
	"maps"
	"slices"
)

// formValues is everything the browser posted, keyed by name.
//
// A multiselect posts one entry per chosen option. Toggles and radio
// groups can post an empty fallback alongside the checked value. Keep all
// entries until the control can interpret them.
type formValues map[string][]string

// One returns the last posted value. Controls with empty fallbacks use
// All to resolve the checked value regardless of serialization order.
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
	return slices.Sorted(maps.Keys(v))
}
