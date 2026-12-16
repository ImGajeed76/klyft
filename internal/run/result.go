package run

import (
	"fmt"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// What a run reports: the values it declared, the meta describing it, and the
// scrub that keeps a secret out of all of it.

// RenderTitle renders a meta block's title, or "" when there is none or it will
// not evaluate: a description that fails to render must not fail the run.
//
// Both callers go through here, because the copy that renders without scrubbing
// is the one that leaks.
func (e *Executor) RenderTitle(meta map[string]config.Expr, scope eval.Scope) string {
	expr, ok := meta[config.MetaTitle]
	if !ok {
		return ""
	}
	text, err := e.cache.EvalString(string(expr), scope)
	if err != nil {
		e.warn("meta title could not be evaluated", "expr", string(expr))
		return ""
	}
	return e.redactSecrets(text)
}

// SkippedTitle names a submit disabled at its call site. Resolve the same
// private inputs as Do, without building the request or rendering its results.
// Even broken wiring must leave the skip intact.
func (e *Executor) SkippedTitle(r *config.Request, wiring map[string]config.Expr, scope eval.Scope) string {
	if r.Meta[config.MetaTitle].IsZero() {
		return ""
	}
	title, err := e.cache.Get(string(r.Meta[config.MetaTitle]))
	if err != nil {
		return ""
	}
	// Limit input resolution to what the title needs. An unrelated missing
	// required value must not discard an otherwise usable description.
	subset := *r
	subset.InputOrder = e.titleInputs(r, wiring, title)
	resolved, err := e.builder.resolveInputs(&subset, wiring, scope, nil, nil)
	if err != nil {
		return ""
	}
	return e.availableTitle(r, withInputs(nil, resolved))
}

// A default can only read earlier inputs. One backwards pass therefore finds
// its dependencies too, then the ordinary resolver runs in declaration order.
func (e *Executor) titleInputs(r *config.Request, wiring map[string]config.Expr, title *eval.Template) []string {
	needed := make(map[string]bool)
	for _, name := range title.Deps() {
		needed[name] = true
	}
	var inputs []string
	for _, name := range slices.Backward(r.InputOrder) {
		if !needed[name] {
			continue
		}
		inputs = append(inputs, name)
		decl := r.Input[name]
		if !wiring[name].IsZero() || !decl.Default.IsExpr() {
			continue
		}
		if decl.Env != "" {
			if _, set := os.LookupEnv(decl.Env); set {
				continue
			}
		}
		if t, err := e.cache.Get(string(decl.Default.Expr)); err == nil {
			for _, dep := range t.Deps() {
				needed[dep] = true
			}
		}
	}
	slices.Reverse(inputs)
	return inputs
}

// A skipped request never has a response. Keep the ID fallback when a title
// depends on an absent value instead of interpolating "undefined".
func (e *Executor) availableTitle(r *config.Request, scope eval.Scope) string {
	title := r.Meta[config.MetaTitle]
	if title.IsZero() {
		return ""
	}
	t, err := e.cache.Get(string(title))
	if err != nil {
		return ""
	}
	for _, dep := range t.Deps() {
		if scope[dep] == nil {
			return ""
		}
	}
	return e.RenderTitle(r.Meta, scope)
}

// RenderDetails renders the rest of a meta block, in the order the file wrote
// it, dropping any pair that will not evaluate or comes out empty.
func (e *Executor) RenderDetails(
	meta map[string]config.Expr, keys []string, scope eval.Scope,
) []Detail {
	out := make([]Detail, 0, len(keys))
	for _, name := range keys {
		text, err := e.cache.EvalString(string(meta[name]), scope)
		if err != nil {
			e.warn("meta could not be evaluated", "key", name)
			continue
		}
		if text == "" {
			continue
		}
		out = append(out, Detail{Name: name, Value: e.redactSecrets(text)})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Diagnostics may be logged. Mask visible credentials here as well.
func (e *Executor) redact(text string) string {
	text = e.redactSecrets(text)
	for _, username := range e.usernames {
		text = strings.ReplaceAll(text, username, "[redacted]")
	}
	return text
}

func (e *Executor) redactSecrets(text string) string {
	for _, secret := range e.secrets {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	return text
}

// Only explicitly visible credentials can match ordinary data.
func (e *Executor) maskCredentials(credentials map[string]string) {
	for name, value := range credentials {
		if e.global != nil && slices.ContainsFunc(e.global.Credential, func(c config.Credential) bool {
			return c.Name == name && c.Type == "text"
		}) {
			e.usernames = addSecret(e.usernames, value)
		} else {
			e.noteSecret(value)
		}
	}
}

// addSecret adds one value and the forms it takes on the wire.
//
// A short one is skipped: a credential of "1" would blank every digit in every
// message. The escaped forms come too, because a credential attached to the
// query is percent-encoded into the URL, and the URL is what a transport error
// prints.
func addSecret(out []string, v string) []string {
	const shortest = 6

	if len(v) < shortest || slices.Contains(out, v) {
		return out
	}
	out = append(out, v)
	for _, escaped := range []string{url.QueryEscape(v), url.PathEscape(v)} {
		if escaped != v && !slices.Contains(out, escaped) {
			out = append(out, escaped)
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

	res.Title = e.RenderTitle(r.Meta, scope)
	res.Details = e.RenderDetails(r.Meta, r.MetaKeys(), scope)

	if e.Describe != nil {
		e.Describe(res.Title, res.Details)
	}
}

// collectOutputs evaluates a request's declared outputs.
//
// An output whose expression resolves to nothing contributes nothing under that
// name rather than failing the request, so the name is left as it was. The
// problem surfaces where the value is consumed, which is where it means
// something.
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
		clean, changed := e.scrub(v)
		if changed {
			res.redactedOutputs = append(res.redactedOutputs, name)
		}
		out[name] = clean
	}
	res.Outputs = out
	return nil
}

// TakePrivate removes an output before the rest enter the shared scope.
// An unavailable or altered code cannot be offered for copying.
func (r *Result) TakePrivate(name string) string {
	value, isText := r.Outputs[name].(string)
	delete(r.Outputs, name)
	if !isText || slices.Contains(r.redactedOutputs, name) {
		return ""
	}
	return value
}

// scrub removes secrets from whatever shape an output carries.
//
// An output is where a value leaves the request for the caller's scope, and from
// there a widget and the page, which is the last point a token an upstream
// echoed back can still be caught.
// Walked by reflection rather than by type switch: a decoded body is []any and
// map[string]any, but an expression may hand back anything expr's own builtins
// produce, and split returns []string. A key is scrubbed too, since a body can
// carry the token as one.
//
// It copies rather than rewriting in place, and reports whether it changed
// anything so an unaffected value is returned as it came.
//
// The response stays in scope for every later output, so scrubbing it in place
// made one output's value depend on which others existed and how they sorted.
// The copy keeps the original's own type: rebuilt as []any and map[string]any,
// a groupBy result lost its integer keys and indexing it stopped working.
func (e *Executor) scrub(v any) (any, bool) {
	if len(e.secrets) == 0 || v == nil {
		return v, false
	}
	if text, ok := v.(string); ok {
		clean := e.redactSecrets(text)
		return clean, clean != text
	}

	shape := reflect.ValueOf(v)
	switch shape.Kind() {
	case reflect.Slice, reflect.Array:
		return e.scrubList(shape, v)
	case reflect.Map:
		return e.scrubMap(shape, v)
	default:
		// A scalar an expression produced, or something with no interior to
		// walk. Only a string can hold a secret, and that is handled above.
		return v, false
	}
}

func (e *Executor) scrubList(shape reflect.Value, v any) (any, bool) {
	var out reflect.Value
	for i := range shape.Len() {
		clean, changed := e.scrub(shape.Index(i).Interface())
		if !changed {
			continue
		}
		if !out.IsValid() {
			out = reflect.MakeSlice(reflect.SliceOf(shape.Type().Elem()), shape.Len(), shape.Len())
			reflect.Copy(out, shape)
		}
		set(out.Index(i), clean)
	}
	if !out.IsValid() {
		return v, false
	}
	return out.Interface(), true
}

func (e *Executor) scrubMap(shape reflect.Value, v any) (any, bool) {
	var out reflect.Value
	for _, key := range shape.MapKeys() {
		clean, changed := e.scrub(shape.MapIndex(key).Interface())

		// A body can carry the token as a key, so the key moves too.
		newKey, renamed := key, false
		if name, ok := key.Interface().(string); ok {
			if fixed := e.redactSecrets(name); fixed != name {
				newKey, renamed, changed = reflect.ValueOf(fixed).Convert(key.Type()), true, true
			}
		}
		if !changed {
			continue
		}
		if !out.IsValid() {
			out = reflect.MakeMapWithSize(shape.Type(), shape.Len())
			for _, k := range shape.MapKeys() {
				out.SetMapIndex(k, shape.MapIndex(k))
			}
		}
		if renamed {
			out.SetMapIndex(key, reflect.Value{})
		}
		setKeyed(out, newKey, clean)
	}
	if !out.IsValid() {
		return v, false
	}
	return out.Interface(), true
}

// set assigns into a slice element when the type still fits.
func set(dst reflect.Value, v any) {
	if rv := reflect.ValueOf(v); rv.IsValid() && rv.Type().AssignableTo(dst.Type()) {
		dst.Set(rv)
	}
}

// setKeyed assigns into a map when the type still fits.
func setKeyed(m, key reflect.Value, v any) {
	if rv := reflect.ValueOf(v); rv.IsValid() && rv.Type().AssignableTo(m.Type().Elem()) {
		m.SetMapIndex(key, rv)
	}
}

func (e *Executor) fail(res *Result, start time.Time, format string, args ...any) *Result {
	res.Outcome = OutcomeError
	if res.Status == 0 && res.Cause == "" {
		// Resolving inputs or building the request failed before sending.
		res.Cause = "request"
	}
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

// noteSecret adds a value klyft must keep out of everything it records.
//
// The store's copy of each credential is seeded at construction. This is for
// the wire form, which differs whenever the config wraps it. See
// Builder.noteSecret.
func (e *Executor) noteSecret(v string) {
	e.secrets = addSecret(e.secrets, v)
}
