package config

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

// Each compute assignment gets its own entry in document order.
const (
	BlockCompute = "compute"
	BlockSubmit  = "submit"
	BlockSection = "section"
)

// Compute binds local values without a network call.
type Compute map[string]Value

// Section starts a new row without opening a scope.
type Section struct {
	Title       string `toml:"title"`
	Description string `toml:"description"`
}

// RowAction is one item in an actions column.
type RowAction struct {
	Action
	Label    string `toml:"label"`
	Disabled Expr   `toml:"disabled"`
}

// Button controls the final submit button of a klyft.
type Button struct {
	Label   string `toml:"label"`
	Icon    string `toml:"icon"`
	Style   string `toml:"style"`
	Confirm Value  `toml:"confirm"`
}

// InlineCall is expanded once so inline and standalone requests share the executor.
type InlineCall struct {
	Send     *Send           `toml:"send"`
	Response *Response       `toml:"response"`
	Poll     *Poll           `toml:"poll"`
	Output   map[string]Expr `toml:"output"`
	Meta     map[string]Expr `toml:"meta"`
	Target   *Request        `toml:"-"`
}

type normalizer struct {
	file, id string
	d        *Diagnostics
	cfg      *Config
	serial   int
}

func (n *normalizer) resolve(id string) string {
	if strings.HasPrefix(id, "./") {
		return path.Join(path.Dir(n.id), id)
	}
	return id
}

func validName(name string) bool {
	t, err := parser.Parse(name)
	if err != nil {
		return false
	}
	ident, ok := t.Node.(*ast.IdentifierNode)
	return ok && ident.Value == name && name != "$env"
}

func (n *normalizer) expand(where string, names []string, into *map[string]Expr) {
	for _, name := range names {
		if !validName(name) {
			n.d.Errorf(n.file, 0, "%s needs a single identifier, got %q", where, name)
			continue
		}
		if _, ok := (*into)[name]; ok {
			n.d.Errorf(n.file, 0, "%s supplies %q more than once", where, name)
			continue
		}
		if *into == nil {
			*into = make(map[string]Expr)
		}
		(*into)[name] = Expr("{{ " + name + " }}")
	}
}

func (n *normalizer) poll(p *Poll) {
	if p == nil {
		return
	}
	p.Use = n.resolve(p.Use)
	n.expand("poll pass", p.Pass, &p.Input)
	if p.Send != nil && (p.Use != "" || p.Input != nil || p.Pass != nil) {
		n.d.Errorf(n.file, 0, "inline poll cannot set use, pass or input")
	}
}

func (n *normalizer) inline(c *InlineCall, wired bool, kind string, keys []toml.Key) {
	if c.Send == nil {
		if c.Poll != nil || c.Response != nil || c.Output != nil || c.Meta != nil {
			n.d.Errorf(n.file, 0, "%s requires an inline send block", kind)
		}
		return
	}
	if wired {
		n.d.Errorf(n.file, 0, "inline %s cannot also set a destination, pass or input", kind)
	}
	n.poll(c.Poll)
	n.serial++
	id := fmt.Sprintf("%s/%s-%d", n.id, kind, n.serial)
	r := &Request{File: n.file, ID: id, Inline: true, Send: *c.Send, Poll: c.Poll, Output: c.Output, Meta: c.Meta, MetaOrder: tableKeys(keys, MetaTable)}
	if c.Response != nil {
		r.Response = *c.Response
	}
	c.Target = r
}

func (n *normalizer) calls(calls []UseRef, kind string, keys []toml.Key) {
	nested := blockKeys(keys, kind, len(calls))
	for i := range calls {
		c := &calls[i]
		if c.Once != nil {
			if kind != BlockSubmit {
				n.d.Errorf(n.file, 0, "once requires a submit")
			}
			c.OnceOrder = tableKeys(nested[i], "once")
		}
		c.Use = n.resolve(c.Use)
		n.expand(kind+" pass", c.Pass, &c.Input)
		n.inline(&c.InlineCall, c.Use != "" || c.Input != nil || c.Pass != nil, kind, nested[i])
		if c.Target != nil {
			c.Use = c.Target.ID
		}
		if c.OnError != "" && (kind != BlockSubmit || c.OnError != "stop" && c.OnError != "continue") {
			n.d.Errorf(n.file, 0, "on_error requires a submit and must be stop or continue")
		}
	}
}

func (n *normalizer) action(a *Action, keys []toml.Key) {
	a.Klyft = n.resolve(a.Klyft)
	a.Request = n.resolve(a.Request)
	n.expand("button pass", a.Pass, &a.Input)
	n.inline(&a.InlineCall, a.Request != "" || a.Klyft != "" || a.Input != nil || a.Pass != nil, "action", keys)
	if a.Target != nil {
		if n.cfg.InlineActions == nil {
			n.cfg.InlineActions = make(map[string]*Request)
		}
		n.cfg.InlineActions[a.Target.ID] = a.Target
	}
}

// Ordered assignments cannot be reconstructed by ranging over a Go map.
func ordered(keys []toml.Key, kinds ...string) []BlockRef {
	var out []BlockRef
	seen := make(map[string]int)
	assigned := make(map[string]int)
	for _, key := range keys {
		// A dotted literal has one key per property. Its first property
		// places the whole assignment within this compute block.
		if len(key) >= 2 && key[0] == BlockCompute && assigned[key[1]] != seen[BlockCompute] {
			assigned[key[1]] = seen[BlockCompute]
			out = append(out, BlockRef{Kind: BlockCompute, Index: seen[BlockCompute] - 1, Name: key[1]})
		}
		if len(key) != 1 {
			continue
		}
		kind := key[0]
		if slices.Contains(kinds, kind) {
			out = append(out, BlockRef{Kind: kind, Index: seen[kind]})
		}
		seen[kind]++
	}
	return out
}

func (n *normalizer) form(f *Form, keys []toml.Key) {
	f.Blocks = ordered(keys, BlockElement, BlockRequest)
	n.calls(f.Request, BlockRequest, keys)
	n.expand("export", f.Export, &f.Output)
}

func (n *normalizer) view(v *View, md toml.MetaData) {
	v.Blocks = ordered(md.Keys(), BlockElement, BlockRequest, BlockSection, BlockWidget)
	n.calls(v.Request, BlockRequest, md.Keys())
	widgets := blockKeys(md.Keys(), BlockWidget, len(v.Widget))
	for i := range v.Widget {
		w := &v.Widget[i]
		n.action(&w.Action, widgets[i])
		columns := blockKeys(widgets[i], "column", len(w.Column))
		for j := range w.Column {
			c := &w.Column[j]
			n.action(&c.Action, columns[j])
			actions := blockKeys(columns[j], "action", len(c.Actions))
			for m := range c.Actions {
				n.action(&c.Actions[m].Action, actions[m])
			}
		}
	}
}

func (n *normalizer) klyft(k *Klyft, md toml.MetaData) {
	k.InputOrder = TableKeys(md, "input")
	k.ReviewOrder = TableKeys(md, "review")
	n.calls(k.Request, BlockRequest, md.Keys())
	n.calls(k.Submit, BlockSubmit, md.Keys())
	for _, ref := range ordered(md.Keys(), BlockStep, BlockRequest, BlockSubmit) {
		if ref.Kind == BlockSubmit || len(k.Submission) > 0 {
			if ref.Kind != BlockSubmit && ref.Kind != BlockCompute {
				n.d.Errorf(n.file, 0, "%s cannot follow submit", ref.Kind)
				continue
			}
			k.Submission = append(k.Submission, ref)
		} else {
			k.Blocks = append(k.Blocks, ref)
		}
	}
	n.steps(k, md)
}

func (n *normalizer) steps(k *Klyft, md toml.MetaData) {
	keys := blockKeys(md.Keys(), BlockStep, len(k.Step))
	for i := range k.Step {
		st := &k.Step[i]
		st.Form = n.resolve(st.Form)
		n.expand("step pass", st.Pass, &st.Input)
		if st.Element == nil && st.Compute == nil && st.Request == nil {
			continue
		}
		if st.Form != "" || st.Input != nil || st.Pass != nil {
			n.d.Errorf(n.file, 0, "inline step cannot set form, pass or input")
		}
		st.Inline = &Form{ID: k.ID, File: k.File, Inline: true, Element: st.Element, Compute: st.Compute, Request: st.Request}
		n.form(st.Inline, keys[i])
	}
}

// TOML inline arrays only report a single key for all entries. There
// is no recoverable document order for the blocks nested inside them.
func (n *normalizer) validBlocks(md toml.MetaData) bool {
	for _, key := range md.Keys() {
		if len(key) != 1 {
			continue
		}
		switch key[0] {
		case BlockStep, BlockCompute, BlockRequest, BlockElement, BlockSubmit, BlockWidget, BlockSection:
			if md.Type(key...) != "ArrayHash" {
				n.d.Errorf(n.file, 0, "write ordered blocks as [[%s]]", key.String())
				return false
			}
		}
	}
	return true
}

// MetaData.Type keeps only the last declaration at a path shared by
// multiple parents. Read the parsed values from the same document to tell
// an inline array ([]any) from an array of tables ([]map[string]any) in
// each parent, even when the array contains only one block.
func (n *normalizer) validNestedBlocks(md toml.MetaData, document toml.Primitive) bool {
	var raw struct {
		Steps   []map[string]any `toml:"step"`
		Widgets []map[string]any `toml:"widget"`
	}
	if err := md.PrimitiveDecode(document, &raw); err != nil {
		addTOMLError(n.d, n.file, err)
		return false
	}
	for i, step := range raw.Steps {
		for _, kind := range []string{BlockElement, BlockCompute, BlockRequest} {
			if _, inline := step[kind].([]any); inline {
				n.d.Errorf(n.file, 0, "step %d: write ordered blocks as [[step.%s]]", i+1, kind)
				return false
			}
		}
	}
	for i, widget := range raw.Widgets {
		if _, inline := widget["column"].([]any); inline {
			n.d.Errorf(n.file, 0, "widget %d: write ordered blocks as [[widget.column]]", i+1)
			return false
		}
		columns, ok := widget["column"].([]map[string]any)
		if !ok {
			continue
		}
		for j, column := range columns {
			if _, inline := column["action"].([]any); inline {
				n.d.Errorf(n.file, 0, "widget %d, column %d: write ordered blocks as [[widget.column.action]]", i+1, j+1)
				return false
			}
		}
	}
	return true
}

// Strip a parent array of tables while keeping each instance separate.
// Inline forms and inline metadata then follow the same rules as files.
func blockKeys(keys []toml.Key, kind string, size int) [][]toml.Key {
	out := make([][]toml.Key, size)
	index := -1
	for _, key := range keys {
		if key[0] != kind {
			continue
		}
		if len(key) == 1 {
			index++
			continue
		}
		if index >= 0 && index < size {
			out[index] = append(out[index], key[1:])
		}
	}
	return out
}
