package run

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// What a run reports: the values it declared, the meta describing it, and the
// scrub that keeps a credential out of all of it.

// Redact scrubs credential values out of text a caller keeps.
//
// Exported for a klyft's own meta, which the server renders rather than this
// package: without it that surface would be the one place a credential an
// upstream echoed back could reach the run JSON unscrubbed.
func (e *Executor) Redact(text string) string { return e.redact(text) }

// redact replaces every credential value with a marker.
func (e *Executor) redact(text string) string {
	for _, secret := range e.secrets {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	return text
}

// secretValues collects the values worth scrubbing. A short one is skipped: a
// credential of "1" would blank every digit in every message.
func secretValues(credentials map[string]string) []string {
	const shortest = 6

	out := make([]string, 0, len(credentials))
	for _, v := range credentials {
		if len(v) < shortest {
			continue
		}
		// The escaped forms too. A credential attached to the query is
		// percent-encoded into the URL, and the URL is what a transport error
		// carries, so a token holding = or @ or ! would otherwise be scrubbed
		// in the shape nothing ever prints.
		out = append(out, v)
		for _, escaped := range []string{url.QueryEscape(v), url.PathEscape(v)} {
			if escaped != v && !slices.Contains(out, escaped) {
				out = append(out, escaped)
			}
		}
	}
	return out
}

// describe renders the request's meta into res and tells whoever is watching.
//
// Called once before the request is sent and once with the response in scope,
// so a pair reading only inputs shows immediately and one reading the response
// fills in when it can. The second scope contains the first, so the second pass
// can only render more; it starts from nothing rather than adding to what the
// first left, the way re-running any block in klyft replaces its output.
func (e *Executor) describe(r *config.Request, scope eval.Scope, res *Result) {
	if len(r.Meta) == 0 {
		return
	}

	res.Title, res.Details = "", nil
	e.collectMeta(r, scope, res)

	if e.Describe != nil {
		e.Describe(res.Title, res.Details)
	}
}

// collectMeta renders what the request said is worth knowing about this run.
//
// A pair that will not evaluate is dropped: a description that fails to render
// must not fail the run.
func (e *Executor) collectMeta(r *config.Request, scope eval.Scope, res *Result) {
	// Scrubbed here rather than on the way out, because describe hands these to
	// the Describe callback before the Result is returned. A meta pair naming a
	// credential is refused at load, but one reading the response reaches this
	// from an upstream that echoes a rejected token back.
	if expr, ok := r.Meta[config.MetaTitle]; ok {
		if v, err := e.cache.EvalString(string(expr), scope); err == nil {
			res.Title = e.redact(v)
		}
	}
	for _, name := range r.MetaKeys() {
		v, err := e.cache.EvalString(string(r.Meta[name]), scope)
		if err != nil || v == "" {
			continue
		}
		res.Details = append(res.Details, Detail{Name: name, Value: e.redact(v)})
	}
}

// collectOutputs evaluates a request's declared outputs.
//
// An output whose expression resolves to nothing leaves the name unset rather
// than failing the request. The error surfaces where the value is consumed,
// which is where it means something.
func (e *Executor) collectOutputs(r *config.Request, scope eval.Scope, res *Result) error {
	// Assigned only once every expression has evaluated, so a request that fails
	// partway contributes nothing rather than the outputs before the bad one.
	// The chains that draw a page merge whatever comes back.
	out := make(map[string]any, len(r.Output))
	for _, name := range sortedKeys(r.Output) {
		v, err := e.cache.Eval(string(r.Output[name]), scope)
		if err != nil {
			return fmt.Errorf("output %q: %w", name, err)
		}
		if v == nil {
			continue
		}
		out[name] = v
	}
	res.Outputs = out
	return nil
}

func (e *Executor) fail(res *Result, start time.Time, format string, args ...any) *Result {
	res.Outcome = OutcomeError
	res.Message = fmt.Sprintf(format, args...)
	res.Elapsed = e.now().Sub(start)
	return res
}

// skip ends a run that deliberately did nothing.
func (e *Executor) skip(res *Result, start time.Time, msg string) *Result {
	res.Outcome = OutcomeSkipped
	res.Message = msg
	res.Elapsed = e.now().Sub(start)
	return res
}
