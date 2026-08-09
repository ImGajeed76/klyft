// Package run builds and executes the HTTP requests a klyft config describes.
//
// Building is separated from executing on purpose. Turning a request file plus
// a set of values into an http.Request is a pure function with no network and no
// clock, which is the single highest-value thing to test in klyft: a wrong body
// does not crash, it quietly creates the wrong thing upstream.
package run

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// Builder turns request definitions into HTTP requests.
type Builder struct {
	global *config.Global
	cache  *eval.Cache

	// credentials holds resolved credential values by name. Values reach here
	// from the visitor's cookie or the environment, never from config.
	credentials map[string]string

	// secrets accumulates what each credential-reading expression rendered to
	// during one build. Reset per build; handed to the executor on Built.
	secrets []string

	// notingOff suppresses that capture while a render with no real credential
	// in it runs, so the scrub never learns a spelling that holds no secret.
	notingOff bool
}

// NewBuilder makes a builder for one config and one visitor's credentials.
func NewBuilder(global *config.Global, cache *eval.Cache, credentials map[string]string) *Builder {
	if cache == nil {
		cache = eval.NewCache()
	}
	return &Builder{global: global, cache: cache, credentials: credentials}
}

// Built is a request ready to send, with enough context to explain itself.
//
// The rendered fields exist so debug mode and the run panel can show what klyft
// would send without re-deriving it, and so a golden test can assert on the
// exact bytes.
type Built struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte

	// TLSVerify is the effective setting after per-request override.
	TLSVerify bool
	// Credentials names the credentials attached. Names only, never values, so
	// it is safe to log or show.
	//
	// Nothing renders it today. It exists so a test can assert which credentials
	// a request received, which is how the rule that a foreign host receives
	// none is checked directly rather than inferred from a missing header.
	Credentials []string

	// SafeURL is the same URL rendered with every credential blank, for the one
	// message that names the endpoint. Scrubbing the real URL afterwards would
	// mean recognising whatever the config encoded the token into; this has
	// nothing to recognise. Empty when even the blank render failed.
	SafeURL string

	// Secrets is what a credential's own wrapper became on the wire, for the
	// scrub to match on if an upstream echoes it back. That value is the auth
	// material by definition, unlike anything a wire block merely derived.
	Secrets []string
}

// HTTPRequest turns the built request into one the standard library can send.
func (b *Built) HTTPRequest() (*http.Request, error) {
	var body *bytes.Reader
	if len(b.Body) > 0 {
		body = bytes.NewReader(b.Body)
	} else {
		body = bytes.NewReader(nil)
	}

	req, err := http.NewRequest(b.Method, b.URL, body) //nolint:noctx // context is attached by the executor, which owns timeouts
	if err != nil {
		return nil, fmt.Errorf("building request: %w", err)
	}
	req.Header = b.Header.Clone()
	return req, nil
}

// Build renders a request definition against a set of values.
//
// scope is what the caller has in hand, and wiring is what it chose to hand
// over. A caller passing extra values changes nothing, which is what keeps a
// request reusable across callers that name things differently.
func (b *Builder) Build(r *config.Request, wiring map[string]config.Expr, scope eval.Scope) (*Built, error) {
	return b.build(r, wiring, scope, nil)
}

// BuildSupplied renders a request whose inputs are already values.
//
// A row button's wiring is rendered into its query string when the row draws,
// so by the time a click arrives there is nothing left to evaluate.
func (b *Builder) BuildSupplied(r *config.Request, inputs eval.Scope) (*Built, error) {
	return b.build(r, nil, inputs, inputs)
}

func (b *Builder) build(
	r *config.Request, wiring map[string]config.Expr, scope, supplied eval.Scope,
) (*Built, error) {
	local, err := b.resolveInputs(r, wiring, scope, supplied)
	if err != nil {
		return nil, err
	}
	return b.buildWith(r, local)
}

// buildWith renders the wire from inputs that are already resolved.
func (b *Builder) buildWith(r *config.Request, local eval.Scope) (*Built, error) {
	b.secrets = nil

	target, relative, err := b.buildURL(r, local)
	if err != nil {
		return nil, err
	}

	header, err := b.buildHeader(r.Send.Header, local)
	if err != nil {
		return nil, err
	}

	body, err := b.buildBody(r.Send.Body, local)
	if err != nil {
		return nil, err
	}
	if body != nil {
		header.Set("Content-Type", "application/json")
	}

	built := &Built{
		Method:    r.MethodOrDefault(),
		URL:       target.String(),
		SafeURL:   b.safeURL(r, local, target),
		Header:    header,
		Body:      body,
		TLSVerify: b.tlsVerify(r),
	}

	if err = b.attachCredentials(built, r, relative, local); err != nil {
		return nil, err
	}
	built.Secrets = b.secrets
	return built, nil
}

// buildURL renders the path and query into an absolute URL, reporting whether
// it resolved against the configured base.
func (b *Builder) buildURL(r *config.Request, scope eval.Scope) (*url.URL, bool, error) {
	rawPath, err := b.cache.EvalURL(string(r.Send.Path), scope)
	if err != nil {
		return nil, false, fmt.Errorf("path: %w", err)
	}
	b.noteSecret(string(r.Send.Path), scope, rawPath, b.cache.EvalURL)
	target, relative, err := b.resolveURL(rawPath)
	if err != nil {
		return nil, false, err
	}
	if err = b.applyQuery(target, r.Send.Query, scope); err != nil {
		return nil, false, err
	}
	return target, relative, nil
}

// safeURL renders the same URL a second time with every credential blank, and
// never attaches one, so the result holds no secret to leak.
func (b *Builder) safeURL(r *config.Request, scope eval.Scope, target *url.URL) string {
	if len(b.credentials) == 0 {
		return target.String()
	}

	// This render has no secret in it by construction, so nothing it produces is
	// one. Without this the scrub learns the blanked spelling and redacts it out
	// of every later message.
	b.notingOff = true
	defer func() { b.notingOff = false }()

	blank := maps.Clone(scope)
	blank[config.BuiltinCredential] = decoyValues(b.credentials, "")
	safe, _, err := b.buildURL(r, blank)
	if err != nil {
		// Only reachable from a path that is nothing but a credential. The
		// message then names no endpoint rather than falling back to the real
		// URL, which is the thing being avoided.
		return ""
	}
	return safe.String()
}

// resolveURL turns a rendered path into an absolute URL, reporting whether it
// resolved against the configured base.
//
// That distinction is security-relevant, not cosmetic: credentials attach only
// to requests that stayed on the base URL, so a request written against some
// public API cannot carry the upstream's token to a third party.
func (b *Builder) resolveURL(rawPath string) (target *url.URL, relative bool, err error) {
	parsed, err := url.Parse(rawPath)
	if err != nil {
		return nil, false, fmt.Errorf("path %q is not a valid URL: %w", rawPath, err)
	}

	if parsed.IsAbs() {
		base := b.baseURL()
		// An absolute path that happens to name the same host as the base is
		// still the base, and should still receive credentials.
		if base != nil && config.SameOrigin(base, parsed) {
			return parsed, true, nil
		}
		return parsed, false, nil
	}

	base := b.baseURL()
	if base == nil {
		return nil, false, fmt.Errorf("path %q is relative: %w", rawPath, ErrNoBaseURL)
	}

	// Join the escaped forms: url.Parse decodes %2F into Path, so joining Path
	// would put the escaped value's separator back into the URL. The base's own
	// query and fragment are dropped; only scheme, host and path are joined.
	escaped := strings.TrimSuffix(base.EscapedPath(), "/") + "/" +
		strings.TrimPrefix(parsed.EscapedPath(), "/")
	decoded, err := url.PathUnescape(escaped)
	if err != nil {
		return nil, false, fmt.Errorf("path %q is not a valid URL: %w", rawPath, err)
	}

	joined := *base
	joined.Path = decoded
	// RawPath is what URL.String writes, when it is a valid encoding of Path.
	joined.RawPath = escaped
	joined.RawQuery = parsed.RawQuery
	return &joined, true, nil
}

// noteSecret records rendered text that carries a credential's own bytes.
//
// Rendered again with each credential replaced by a run of the same length.
// What changes is what the secret's bytes contributed; what stays the same is
// the config's own words, a branch on whether a credential is set, and a
// measure of how long one is. Both halves matter: without the comparison klyft
// redacts the literal "production" out of its own config, and without recording
// what changed a token any expression encoded goes out unwatched.
//
// Two decoys, because one that happened to equal the real credential would
// compare equal and read as carrying nothing.
func (b *Builder) noteSecret(src string, scope eval.Scope, rendered string, render renderFunc) {
	if rendered == "" || len(b.credentials) == 0 || b.notingOff {
		return
	}

	t, err := b.cache.Get(src)
	if err != nil || !slices.Contains(t.Deps(), config.BuiltinCredential) {
		return
	}

	var out [2]string
	var failed [2]bool
	for i, fill := range []string{"a", "b"} {
		decoy := maps.Clone(scope)
		decoy[config.BuiltinCredential] = decoyValues(b.credentials, fill)

		text, err := render(src, decoy)
		out[i], failed[i] = text, err != nil
	}

	// Two decoys that render and agree carry nothing of the secret: the answer
	// did not move when its bytes did. Anything else is recorded.
	//
	// Both failing is the important half. A run of one letter has no structure,
	// so split(tok, '.')[1] and fromJSON(tok).key succeed on the real value and
	// fail on every decoy. Reading that silence as "carries nothing" walked a
	// JWT payload onto the page.
	if !failed[0] && !failed[1] && out[0] == out[1] {
		return
	}
	b.secrets = append(b.secrets, rendered)
}

// renderFunc is how one expression was turned into the text that went out.
//
// The decoy has to be rendered by the same function as the real value. The path
// goes through EvalURL, which percent-escapes each result, and comparing that
// against an EvalString decoy made an unrelated space in another expression look
// like the secret's doing.
type renderFunc func(src string, scope eval.Scope) (string, error)

// stringifyRender matches what a wire block does: evaluate, then stringify.
// EvalString is not the same function, and a decoy rendered by the wrong one
// compares two things that were never going to agree.
func (b *Builder) stringifyRender(src string, scope eval.Scope) (string, error) {
	out, err := b.cache.Eval(src, scope)
	if err != nil {
		return "", err
	}
	return eval.Stringify(out), nil
}

// decoyValues is the credential map with every value replaced by a run of the
// same length, keys intact so an expression reaching for one still finds it.
//
// Same length, so an expression that only measures a credential renders
// identically and is not mistaken for one that spells it out.
func decoyValues(credentials map[string]string, fill string) map[string]any {
	out := make(map[string]string, len(credentials))
	for name, v := range credentials {
		out[name] = strings.Repeat(fill, len(v))
	}
	return credentialScope(out)
}

// credentialScope is how a credential map looks to an expression.
//
// One place, because a decoy render has to be indistinguishable in shape from
// the real one. A name nothing declares reads as nil on map[string]any and as
// "" on map[string]string, so building the two differently makes an expression
// that branches on a missing credential render differently for reasons that
// have nothing to do with the secret.
func credentialScope(credentials map[string]string) map[string]any {
	out := make(map[string]any, len(credentials))
	for name, v := range credentials {
		out[name] = v
	}
	return out
}

// baseURL parses the configured base once per call. It returns nil when none is
// set, which is legal for a config whose requests are all absolute.
func (b *Builder) baseURL() *url.URL {
	if b.global == nil || b.global.API.BaseURL == "" {
		return nil
	}
	parsed, err := url.Parse(b.global.API.BaseURL)
	if err != nil {
		return nil
	}
	return parsed
}

// applyQuery renders query parameters onto the URL.
func (b *Builder) applyQuery(target *url.URL, params map[string]config.Value, scope eval.Scope) error {
	if len(params) == 0 {
		return nil
	}
	q := target.Query()
	for _, key := range sortedKeys(params) {
		v, err := b.valueOf(params[key], scope)
		if err != nil {
			return fmt.Errorf("query %q: %w", key, err)
		}
		if v == nil {
			continue
		}
		q.Set(key, eval.Stringify(v))
	}
	target.RawQuery = q.Encode()
	return nil
}

// buildHeader renders request headers.
func (b *Builder) buildHeader(headers map[string]config.Value, scope eval.Scope) (http.Header, error) {
	out := make(http.Header, len(headers))
	for _, key := range sortedKeys(headers) {
		v, err := b.valueOf(headers[key], scope)
		if err != nil {
			return nil, fmt.Errorf("header %q: %w", key, err)
		}
		if v == nil {
			continue
		}
		out.Set(key, eval.Stringify(v))
	}
	return out, nil
}

// buildBody renders the JSON body, preserving each value's type.
//
// This is why config values distinguish literal from expression: `full = true`
// must reach the upstream as JSON true, and `replicas = "{{ count }}"` as a
// JSON number, not as the strings "true" and "3".
func (b *Builder) buildBody(fields map[string]config.Value, scope eval.Scope) ([]byte, error) {
	if len(fields) == 0 {
		return nil, nil
	}

	out := make(map[string]any, len(fields))
	for _, key := range sortedKeys(fields) {
		v, err := b.valueOf(fields[key], scope)
		if err != nil {
			return nil, fmt.Errorf("body %q: %w", key, err)
		}
		out[key] = v
	}

	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encoding body: %w", err)
	}
	return encoded, nil
}

// tlsVerify resolves the effective certificate-checking setting.
func (b *Builder) tlsVerify(r *config.Request) bool {
	if r.Send.TLSVerify != nil {
		return *r.Send.TLSVerify
	}
	if b.global == nil {
		return true
	}
	return b.global.TLSVerifyOrDefault()
}

// sortedKeys iterates config maps deterministically, so a rendered request is
// byte-for-byte the same every time and a golden test means something.
func sortedKeys[T any](m map[string]T) []string {
	return slices.Sorted(maps.Keys(m))
}

// ErrNoBaseURL is returned when a relative path has nothing to resolve against.
var ErrNoBaseURL = errors.New("no base_url configured")

// ErrMissingRequired means a required input resolved to nothing, so the request
// should be skipped rather than sent with a hole in it.
var ErrMissingRequired = errors.New("required input not set")
