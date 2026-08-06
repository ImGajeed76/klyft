package config

import (
	"reflect"
	"sort"
	"strings"
	"sync"
)

// knownKeys returns every TOML key name reachable in a type, used to suggest a
// correction when a config mistypes one.
//
// Derived from the struct tags rather than written out by hand, because a
// hand-written list is a second copy of the schema and the two drift the first
// time someone adds a field. See AGENTS.md on not hand-rolling what the language
// already knows.
func knownKeys(t reflect.Type) []string {
	set := make(map[string]bool)
	collectKeys(t, set, make(map[reflect.Type]bool))

	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// collectKeys walks a type tree gathering toml tag names.
//
// visited guards against a type that reaches itself, which would otherwise
// recurse forever.
func collectKeys(t reflect.Type, set map[string]bool, visited map[reflect.Type]bool) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	if t.Kind() == reflect.Map {
		// Map keys are author-chosen names, not schema, so only the value type
		// contributes.
		collectKeys(t.Elem(), set, visited)
		return
	}
	if t.Kind() != reflect.Struct || visited[t] {
		return
	}
	visited[t] = true

	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}

		name, _, _ := strings.Cut(f.Tag.Get("toml"), ",")
		switch name {
		case "-":
			// Not part of the config surface.
			continue
		case "":
			name = strings.ToLower(f.Name)
		}
		set[name] = true

		collectKeys(f.Type, set, visited)
	}
}

// Key sets for the four file kinds and the global file, computed once. Only
// used to suggest a correction, so the cost of building them is paid at most
// once per process.
var (
	globalKeys  = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(Global{})) })
	requestKeys = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(Request{})) })
	formKeys    = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(Form{})) })
	klyftKeys   = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(Klyft{})) })
	viewKeys    = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(View{})) })
)
