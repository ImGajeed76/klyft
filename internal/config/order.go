package config

import "github.com/BurntSushi/toml"

// The array-of-tables names that carry ordered blocks. Forms interleave elements
// and requests, klyfts interleave steps and requests, views interleave widgets
// and requests.
const (
	BlockElement = "element"
	BlockRequest = "request"
	BlockStep    = "step"
	BlockWidget  = "widget"
)

// BlockRef identifies one block in a file by which array of tables it came from
// and its index within that array.
type BlockRef struct {
	Name string // individual assignment for compute blocks
	// Kind is the array-of-tables name the block was declared under, such as
	// "element" or "request".
	Kind string
	// Index is the block's position within its own array, counting from zero.
	Index int
}

// BlockOrder returns every block declared under one of kinds, in the order the
// blocks appear in the document.
//
// This exists because klyft's evaluation model is strictly top to bottom: a form
// is an ordered sequence of elements and requests where each only affects what
// comes below it. A TOML decoder hands back two independent slices, one per
// array of tables, which loses how they were interleaved. Recovering that
// interleaving is not a nicety, the semantics depend on it.
//
// The recovery relies on toml.MetaData.Keys reporting keys in document order and
// emitting a single-element key each time a new [[table]] entry begins. Nested
// keys inside a block, such as [request.input] or [[element.validate]], arrive
// with a length above one and are skipped, so only block starts are counted.
// That behaviour belongs to the TOML library rather than to us, so it is pinned
// by TestBlockOrder rather than assumed.
func BlockOrder(md toml.MetaData, kinds ...string) []BlockRef {
	return ordered(md.Keys(), kinds...)
}

// TableKeys returns the keys written under a top-level table, in document
// order.
//
// A dotted declaration may only appear as [table, key, field]. The first
// field determines the declaration's position, pinned by TestDottedInputs.
func TableKeys(md toml.MetaData, table string) []string {
	return tableKeys(md.Keys(), table)
}

func tableKeys(keys []toml.Key, table string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, key := range keys {
		if len(key) >= 2 && key[0] == table && !seen[key[1]] {
			seen[key[1]] = true
			out = append(out, key[1])
		}
	}
	return out
}
