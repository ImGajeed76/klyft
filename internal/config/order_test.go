package config

import (
	"testing"

	"github.com/BurntSushi/toml"
)

// TestBlockOrder pins behaviour that belongs to the TOML library, not to us:
// that MetaData.Keys reports keys in document order and starts each [[table]]
// entry with a single-element key. klyft's whole evaluation model assumes block
// interleaving survives decoding, so if a library upgrade ever changes this,
// these tests are how we find out.
func TestBlockOrder(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		kinds []string
		want  []BlockRef
	}{
		{
			name:  "empty document",
			src:   ``,
			kinds: []string{"element", "request"},
			want:  nil,
		},
		{
			name: "single kind keeps its order",
			src: `
[[element]]
name = "a"

[[element]]
name = "b"
`,
			kinds: []string{"element", "request"},
			want: []BlockRef{
				{Kind: "element", Index: 0},
				{Kind: "element", Index: 1},
			},
		},
		{
			name: "interleaved kinds keep document order",
			src: `
[[element]]
name = "name"

[[request]]
use = "list-projects"

[[element]]
name = "project"

[[request]]
use = "list-templates"

[[element]]
name = "template"
`,
			kinds: []string{"element", "request"},
			want: []BlockRef{
				{Kind: "element", Index: 0},
				{Kind: "request", Index: 0},
				{Kind: "element", Index: 1},
				{Kind: "request", Index: 1},
				{Kind: "element", Index: 2},
			},
		},
		{
			// The case that would silently corrupt a form: a request declared
			// before any element. If nested keys were miscounted as block
			// starts, this ordering would come back wrong.
			name: "request first",
			src: `
[[request]]
use = "next-version"

[[element]]
name = "name"
`,
			kinds: []string{"element", "request"},
			want: []BlockRef{
				{Kind: "request", Index: 0},
				{Kind: "element", Index: 0},
			},
		},
		{
			// Sub-tables and nested arrays inside a block must not register as
			// blocks of their own.
			name: "nested tables are not blocks",
			src: `
[[element]]
name = "cores"
type = "number"

  [[element.validate]]
  required = true
  min = 1
  message = "at least one"

  [[element.validate]]
  check = "{{ cores % 2 == 0 }}"
  message = "even only"

[[request]]
use = "list-templates"

  [request.input]
  project = "{{ project }}"

[[element]]
name = "template"
`,
			kinds: []string{"element", "request"},
			want: []BlockRef{
				{Kind: "element", Index: 0},
				{Kind: "request", Index: 0},
				{Kind: "element", Index: 1},
			},
		},
		{
			// A view interleaves widgets and requests the same way a form
			// interleaves elements and requests.
			name: "widgets and requests in a view",
			src: `
title = "Deployments"

[[request]]
use = "list-deployments"

[[widget]]
span = 4

[[widget]]

  [[widget.column]]
  label = "Name"

[[request]]
use = "list-projects"
`,
			kinds: []string{"widget", "request"},
			want: []BlockRef{
				{Kind: "request", Index: 0},
				{Kind: "widget", Index: 0},
				{Kind: "widget", Index: 1},
				{Kind: "request", Index: 1},
			},
		},
		{
			// Top-level tables that are not block kinds, such as [input] and
			// [output] on a request file, must be ignored even though they also
			// produce single-element keys.
			name: "unrelated top-level tables are ignored",
			src: `
[input]
project = { required = true }

[[element]]
name = "a"

[output]
deployments = "{{ response.data }}"
`,
			kinds: []string{"element", "request"},
			want: []BlockRef{
				{Kind: "element", Index: 0},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var v map[string]any
			md, err := toml.Decode(tt.src, &v)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}

			got := BlockOrder(md, tt.kinds...)

			if len(got) != len(tt.want) {
				t.Fatalf("got %d blocks %v, want %d %v", len(got), got, len(tt.want), tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("block %d: got %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// TestBlockOrderIndicesAddressDecodedSlices checks the contract that makes
// BlockRef useful: an index must address the matching entry in the slice a
// decoder produced for that kind. An order that does not line up with the
// decoded data is worse than no order at all.
func TestBlockOrderIndicesAddressDecodedSlices(t *testing.T) {
	src := `
[[element]]
name = "first"

[[request]]
use = "req-a"

[[element]]
name = "second"

[[request]]
use = "req-b"
`
	var doc struct {
		Element []struct {
			Name string `toml:"name"`
		} `toml:"element"`
		Request []struct {
			Use string `toml:"use"`
		} `toml:"request"`
	}

	md, err := toml.Decode(src, &doc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	var walked []string
	for _, ref := range BlockOrder(md, "element", "request") {
		switch ref.Kind {
		case "element":
			walked = append(walked, doc.Element[ref.Index].Name)
		case "request":
			walked = append(walked, doc.Request[ref.Index].Use)
		}
	}

	want := []string{"first", "req-a", "second", "req-b"}
	if len(walked) != len(want) {
		t.Fatalf("got %v, want %v", walked, want)
	}
	for i := range want {
		if walked[i] != want[i] {
			t.Fatalf("got %v, want %v", walked, want)
		}
	}
}

// TestTableKeys pins the other library behaviour klyft leans on: that a key
// written inside a table arrives as a two-element path, parent first, in
// document order.
//
// A decoder that stopped reporting the parent key would return nothing here
// rather than fail, so [meta] would quietly stop rendering.
func TestTableKeys(t *testing.T) {
	var doc struct {
		Meta  map[string]string `toml:"meta"`
		Other map[string]string `toml:"other"`
	}
	md, err := toml.Decode(`
title = "not in a table"

[meta]
zebra = "z"
alpha = "a"
title = "t"

[other]
ignored = "x"
`, &doc)
	if err != nil {
		t.Fatalf("decoding: %v", err)
	}

	// Written out of alphabetical order on purpose: a sorted result passes a
	// test whose keys happen to be sorted, and proves nothing. The bare `title`
	// above is not a key in the table, and neither are [other]'s.
	got := TableKeys(md, "meta")
	want := []string{"zebra", "alpha", "title"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}

	// A table nobody wrote has no keys.
	if got := TableKeys(md, "missing"); got != nil {
		t.Errorf("a table nobody wrote has no keys, got %v", got)
	}
}
