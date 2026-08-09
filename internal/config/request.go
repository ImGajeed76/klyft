package config

import "github.com/BurntSushi/toml"

// InputDecl declares one value a unit requires from its caller.
//
// This is half of an interface; the other half is the call site, which maps
// caller expressions onto these names. Declaring inputs is what lets klyft check
// wiring at load time instead of leaving it for the browser to discover, and it
// is why a request is not coupled to whatever its callers happen to name things.
type InputDecl struct {
	// Required means the unit cannot run without a value.
	//
	// Two different questions share this word, checked at different times. At
	// load time: is a name in scope at the call site at all? At run time: does
	// it have a value yet? A missing value skips the request rather than
	// blocking, because the evaluation chain always runs end to end.
	Required bool `toml:"required"`

	// Default supplies a value when the caller omits one.
	Default Value `toml:"default"`

	// Env reads the value from the process environment at run time. This is how
	// a secret reaches a request without being written into a config file that
	// lives in version control.
	Env string `toml:"env"`

	// Value fixes the input to a constant, for a value the caller has no say in.
	Value Value `toml:"value"`
}

// AnswersItself reports whether the declaration supplies a value without the
// caller saying anything, which is what excuses a call site from wiring it.
func (d InputDecl) AnswersItself() bool {
	return !d.Default.IsZero() || !d.Value.IsZero() || d.Env != ""
}

// Poll describes how to wait for an operation that outlives its response.
//
// A request is async precisely when it has one of these. There is no separate
// flag, so a boolean and a block can never contradict each other.
//
// One mechanism covers every async shape in the wild, because they differ only
// in where you poll and how you know it finished: a job id checked at a
// dedicated endpoint, a status URL handed back in a header, or re-reading the
// resource until its own status field says ready. All three are expressed by
// pointing Use at a request file and wiring its inputs from the first response.
type Poll struct {
	// Use names the request file to poll with.
	Use string `toml:"use"`

	// Input wires that request's inputs, evaluated with the outer request's
	// response in scope.
	Input map[string]Expr `toml:"input"`

	// Interval is the wait between polls.
	Interval Duration `toml:"interval"`

	// Timeout bounds how long klyft keeps waiting.
	//
	// Distinct from Send.Timeout, which bounds a single HTTP call. Reaching this
	// one stops waiting; it does not cancel anything upstream, and the UI must
	// say so.
	Timeout Duration `toml:"timeout"`

	// Until decides when polling stops.
	Until Expr `toml:"until"`

	// Success decides whether the finished operation actually worked. Separate
	// from Until because a task that ends with a bad exit status is finished and
	// failed, which are different questions.
	Success Expr `toml:"success"`

	// Error produces the message shown in the run panel when Success is false.
	Error Expr `toml:"error"`
}

// Send is the only part of a request file that touches the network.
//
// Input and output are klyft's world, variables in and variables out. Everything
// here goes over the wire or governs how it does.
type Send struct {
	// Method is the HTTP method. Defaults to GET when omitted.
	Method string `toml:"method"`

	// Path is absolute when it carries a scheme, otherwise relative to the
	// global base URL.
	Path Expr `toml:"path"`

	// Timeout bounds this single HTTP call. See Poll.Timeout for the other one.
	Timeout Duration `toml:"timeout"`

	// TLSVerify overrides the global setting for this request. Nil means inherit.
	TLSVerify *bool `toml:"tls_verify"`

	// Credential overrides which global credentials attach. Nil means the
	// default rule applies: credentials attach only to requests resolving
	// against the base URL, so an absolute URL to another host gets none and a
	// token cannot walk to a third party by accident. An empty slice sends none
	// explicitly.
	Credential []string `toml:"credential"`

	// Success decides whether the response counts as working. Defaults to an
	// HTTP status below 400, which is almost always right and almost never
	// written; it exists for APIs that answer 200 with an error in the body.
	Success Expr `toml:"success"`

	// Error names which part of a failed response is worth showing, with the
	// response in scope. Without it klyft looks for a few keys APIs commonly
	// use and falls back to the whole body, which is a guess about your API:
	// one that answers a failure with {"message":"ok","errors":[...]} reports
	// "ok". Declare this and there is no guess.
	Error Expr `toml:"error"`

	Header map[string]Value `toml:"header"`
	Query  map[string]Value `toml:"query"`
	Body   map[string]Value `toml:"body"`

	// Poll makes this request async. See Poll.
	Poll *Poll `toml:"poll"`
}

// Request is one HTTP call klyft knows how to make, with a declared interface.
//
// Requests are the only place klyft knows anything about an upstream API, and
// they are reusable: the same file serves a form, a view, a klyft's submit, or
// another request's poll block, because call sites adapt to it rather than the
// other way round.
type Request struct {
	// ID is the file's basename without extension.
	ID string `toml:"-"`
	// File is the path relative to the config root, for diagnostics.
	File string `toml:"-"`

	Input  map[string]InputDecl `toml:"input"`
	Send   Send                 `toml:"send"`
	Output map[string]Expr      `toml:"output"`

	// Disabled skips the request entirely when it evaluates true. A disabled
	// request does not run and produces no outputs.
	Disabled Expr `toml:"disabled"`

	// Meta describes a run of this request in human terms, for the run panel.
	//
	// Any key is allowed, because klyft cannot know what matters about an API it
	// was pointed at. MetaTitle is reserved and becomes the run's label; without
	// it the run is labelled with the request id.
	Meta map[string]Expr `toml:"meta"`

	// MetaOrder is the order the meta keys were written in.
	//
	// Ranging a Go map shuffles, and the run panel re-renders on every poll, so
	// the detail list would reorder itself once a second while someone reads it.
	MetaOrder []string `toml:"-"`
}

// MetaTable is the block meta lives in, and MetaTitle the one reserved key
// inside it: the line a run is labelled with.
const (
	MetaTable = "meta"
	MetaTitle = "title"
)

// DecodeRequest parses one request file.
//
// Exported so a test builds a request exactly as the loader does. A request has
// no interleaved arrays of tables, so unlike the other three kinds it needs no
// block order; only its [meta] keys are order-sensitive, and the decoder does
// not put that on the struct.
func DecodeRequest(id, file, src string) (*Request, toml.MetaData, error) {
	r := &Request{ID: id, File: file}
	md, err := toml.Decode(src, r)
	if err != nil {
		return nil, md, err
	}
	r.MetaOrder = TableKeys(md, MetaTable)
	return r, md, nil
}

// MetaKeys returns the meta keys except title, in file order.
func (r *Request) MetaKeys() []string { return metaKeys(r.MetaOrder) }

// metaKeys drops MetaTitle, which labels the run rather than appearing among
// the facts.
func metaKeys(order []string) []string {
	out := make([]string, 0, len(order))
	for _, name := range order {
		if name != MetaTitle {
			out = append(out, name)
		}
	}
	return out
}

// IsAsync reports whether this request waits for an operation to finish.
func (r *Request) IsAsync() bool { return r.Send.Poll != nil }

// MethodOrDefault returns the configured method, defaulting to GET.
func (r *Request) MethodOrDefault() string {
	if r.Send.Method == "" {
		return "GET"
	}
	return r.Send.Method
}

// UsesSafeMethod reports whether the request's method is one of the three HTTP
// calls a read. It says nothing about what the request does.
//
// klyft cannot tell a read from a write. A GET deletes things in plenty of
// APIs, and the method is the only signal there is, so nothing in normal
// operation decides anything from this. The single caller is debug mode, which
// the operator starts on purpose to look at a config without changing
// anything, and which says in its refusal that the method is what it went on.
func (r *Request) UsesSafeMethod() bool {
	switch r.MethodOrDefault() {
	case "GET", "HEAD", "OPTIONS":
		return true
	default:
		return false
	}
}
