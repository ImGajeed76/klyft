package config

// Step is one page of a klyft: a form, wired to the klyft's state.
type Step struct {
	Title string `toml:"title"`

	// Form is the id of the form this step renders.
	Form string `toml:"form"`

	// Input wires the form's declared inputs from the klyft's scope. Explicit,
	// like every other call site.
	Input map[string]Expr `toml:"input"`

	// Disabled skips this step when it evaluates true.
	Disabled Expr `toml:"disabled"`
}

// Klyft is a task that changes something.
//
// Structure is steps first, then submit, and that ordering is the whole safety
// model: submit is the only place in a klyft where a write happens, so there is
// exactly one path that mutates anything and one place that records runs.
//
// Requests may be interleaved with steps to fetch data the steps need, and they
// follow the same top-to-bottom rule as everywhere else.
type Klyft struct {
	ID   string `toml:"-"`
	File string `toml:"-"`

	Title string `toml:"title"`
	Icon  string `toml:"icon"`

	// Review controls the generated review section shown before submit. It
	// lists the values collected from element blocks, so a klyft never needs a
	// hand-written summary form. Nil means shown.
	Review *bool `toml:"review"`

	Step    []Step   `toml:"step"`
	Request []UseRef `toml:"request"`
	Submit  []UseRef `toml:"submit"`

	// Meta is the result screen, rendered after the submits so it can read what
	// they produced. MetaTitle is reserved: it labels the run and renders
	// earlier, from the step values, so the panel has a name for the work while
	// the work is still going.
	Meta map[string]Expr `toml:"meta"`

	MetaOrder []string `toml:"-"`

	// Blocks is the document order of Step and Request entries. Submit entries
	// are not included: they always run after every step, in their own order.
	Blocks []BlockRef `toml:"-"`
}

// ShowsReview reports whether the generated review section is rendered.
func (k *Klyft) ShowsReview() bool { return boolOr(k.Review, true) }

// MetaKeys returns the meta keys in the order the file wrote them, with title
// omitted because it labels the run rather than appearing among the facts.
func (k *Klyft) MetaKeys() []string {
	out := make([]string, 0, len(k.MetaOrder))
	for _, name := range k.MetaOrder {
		if name != MetaTitle {
			out = append(out, name)
		}
	}
	return out
}

// HasResult reports whether this klyft has anything to show once it has run.
func (k *Klyft) HasResult() bool { return len(k.MetaKeys()) > 0 }
