package config

// Step is one page of a klyft: a form, wired to the klyft's state.
type Step struct {
	Pass    []string  `toml:"pass"`
	Element []Element `toml:"element"`
	Compute []Compute `toml:"compute"`
	Request []UseRef  `toml:"request"`
	Inline  *Form     `toml:"-"`
	Title   string    `toml:"title"`

	// Form is the id of the form this step renders.
	Form string `toml:"form"`

	// Input wires the form's declared inputs from the klyft's scope. Explicit,
	// like every other call site.
	Input map[string]Expr `toml:"input"`

	// Visible determines whether this step participates in the walk.
	Visible Expr `toml:"visible"`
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
	Constants   map[string]any       `toml:"constants"`
	Compute     []Compute            `toml:"compute"`
	Input       map[string]InputDecl `toml:"input"`
	InputOrder  []string             `toml:"-"`
	Submission  []BlockRef           `toml:"-"`
	ReviewOrder []string             `toml:"-"`
	Button      Button               `toml:"button"`
	ID          string               `toml:"-"`
	File        string               `toml:"-"`

	Title string `toml:"title"`
	Icon  string `toml:"icon"`

	// Review is a boolean or a table of labels and expressions.
	Review any `toml:"review"`

	Step    []Step   `toml:"step"`
	Request []UseRef `toml:"request"`
	Submit  []UseRef `toml:"submit"`

	// Meta is the result screen, rendered after the submits so it can read what
	// they produced. MetaTitle is reserved: it labels the run and renders
	// earlier, from the step values, so the panel has a name for the work while
	// the work is still going.
	Meta map[string]Expr `toml:"meta"`

	Copy      []string `toml:"copy"`
	MetaOrder []string `toml:"-"`

	// Blocks holds collection order. Submission starts at the first submit.
	Blocks []BlockRef `toml:"-"`
}

// ShowsReview includes the review page that holds Run in a flow with no steps.
// Submission needs the same review marker even after a live reload.
func (k *Klyft) ShowsReview() bool { return len(k.Step) == 0 || k.Review != false }

// MetaKeys returns the meta keys except title, in file order.
func (k *Klyft) MetaKeys() []string { return metaKeys(k.MetaOrder) }

// HasResult reports whether this klyft has anything to show once it has run.
func (k *Klyft) HasResult() bool { return len(k.MetaKeys()) > 0 || k.HasOneTime() }

// HasOneTime reports whether this flow can issue private result values.
func (k *Klyft) HasOneTime() bool {
	for i := range k.Submit {
		if len(k.Submit[i].Once) > 0 {
			return true
		}
	}
	return false
}
