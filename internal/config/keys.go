package config

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
)

var tomlUnmarshaler = reflect.TypeOf((*toml.Unmarshaler)(nil)).Elem()

// The decoder matches struct fields case-insensitively, while the readers
// that recover document order use exact names. Check the actual tags along
// every path, caching the promoted fields once per struct in this file.
type schemaFields map[reflect.Type]map[string]reflect.Type

func (fields schemaFields) unknownKey(unit any, key toml.Key) toml.Key {
	t := reflect.TypeOf(unit)
	for i, part := range key {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t == reflect.TypeFor[Value]() || t.Kind() == reflect.Interface {
			return nil // Everything inside a literal belongs to the author.
		}
		switch t.Kind() {
		case reflect.Map:
			t = t.Elem() // The name is free, its value can have a schema.
		case reflect.Struct:
			tags := fields.tags(t)
			t = tags[part]
			if t == nil {
				for tag := range tags {
					if strings.EqualFold(tag, part) {
						return key[:i+1]
					}
				}
				return key
			}
		default:
			return key
		}
	}
	return nil
}

func (fields schemaFields) tags(t reflect.Type) map[string]reflect.Type {
	if tags := fields[t]; tags != nil {
		return tags
	}
	tags := make(map[string]reflect.Type)
	for _, field := range reflect.VisibleFields(t) {
		if tag := field.Tag.Get("toml"); tag != "" && tag != "-" {
			tags[tag] = field.Type
		}
	}
	fields[t] = tags
	return tags
}

// knownKeys returns every TOML key name reachable in a type, used to suggest a
// correction when a config mistypes one.
//
// Derived from the struct tags rather than written out by hand, because a
// hand-written list is a second copy of the schema and drifts the first time
// someone adds a field.
func knownKeys(t reflect.Type) []string {
	set := make(map[string]bool)
	collectKeys(t, set, make(map[reflect.Type]bool))

	return slices.Sorted(maps.Keys(set))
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
	// A type that decodes itself from a scalar has no keys inside it, whatever
	// its Go fields look like. Value's are how klyft tells an expression from a
	// literal, and offering `expr` as the correction for a mistyped key names
	// something no config can write.
	if reflect.PointerTo(t).Implements(tomlUnmarshaler) {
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

		// An embedded struct contributes its fields, not its own name: TOML
		// promotes them to the parent table.
		if f.Anonymous && f.Tag.Get("toml") == "" {
			collectKeys(f.Type, set, visited)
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

// Key sets for the four file kinds and the global file. Built lazily and cached,
// since these are only needed when a key is mistyped.
var (
	globalKeys  = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(Global{})) })
	requestKeys = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(Request{})) })
	formKeys    = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(Form{})) })
	klyftKeys   = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(Klyft{})) })
	viewKeys    = sync.OnceValue(func() []string { return knownKeys(reflect.TypeOf(View{})) })
)
