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
	"os"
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

	// Inputs is what the request's declared inputs resolved to.
	//
	// Returned because a request's poll block is part of that request and has to
	// see them. Without this the poll's wiring resolves against the caller's
	// scope alone, so {{ node }} works only when the caller happened to use the
	// same name, which is coupling nobody declared.
	Inputs eval.Scope

	// TLSVerify is the effective setting after per-request override.
	TLSVerify bool
	// Credentials names the credentials attached, for display. Values are
	// deliberately absent so this can be shown and logged safely.
	Credentials []string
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

// Inputs resolves a request's declared inputs without touching the wire.
//
// Separate because `disabled` is answered from them, and a request the config
// turned off must not be able to fail on a path or a body it was never going to
// send. See Executor.execute.
func (b *Builder) Inputs(
	r *config.Request, wiring map[string]config.Expr, scope, supplied eval.Scope,
) (eval.Scope, error) {
	return b.resolveInputs(r, wiring, scope, supplied)
}

// buildWith renders the wire from inputs that are already resolved.
func (b *Builder) buildWith(r *config.Request, local eval.Scope) (*Built, error) {
	rawPath, err := b.cache.EvalURL(string(r.Send.Path), local)
	if err != nil {
		return nil, fmt.Errorf("path: %w", err)
	}

	target, relative, err := b.resolveURL(rawPath)
	if err != nil {
		return nil, err
	}

	if err = b.applyQuery(target, r.Send.Query, local); err != nil {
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
		Header:    header,
		Body:      body,
		Inputs:    local,
		TLSVerify: b.tlsVerify(r),
	}

	if err = b.attachCredentials(built, r, relative, local); err != nil {
		return nil, err
	}
	return built, nil
}

// resolveInputs works out the values a request runs with. See resolveInput for
// the order of authority; a caller cannot override a value the request pinned,
// which is the point of pinning it.
func (b *Builder) resolveInputs(
	r *config.Request, wiring map[string]config.Expr, scope, supplied eval.Scope,
) (eval.Scope, error) {
	local := make(eval.Scope, len(r.Input)+1)

	// Credentials are addressable as credential.<name> wherever a request may
	// attach one.
	if len(b.credentials) > 0 {
		creds := make(map[string]any, len(b.credentials))
		for k, v := range b.credentials {
			creds[k] = v
		}
		local[config.BuiltinCredential] = creds
	}

	// Sorted, so a default reading a sibling sees the same order klyft checked at
	// load, and so a config cannot depend on Go's map iteration.
	for _, name := range sortedKeys(r.Input) {
		decl := r.Input[name]
		v, err := b.resolveInput(name, decl, wiring[name], scope, local, supplied)
		if err != nil {
			return nil, err
		}
		local[name] = v

		// A required input that resolved to nothing means the value it depends
		// on has not been chosen yet. The chain always runs end to end, so this
		// is ordinary rather than exceptional: the request is skipped and the
		// blocks below it render with nothing.
		//
		// Without this a template list would be fetched with an empty node in
		// its path, and the upstream would answer something plausible for the
		// wrong question.
		if decl.Required && isBlank(v) {
			return nil, fmt.Errorf("%w: %q", ErrMissingRequired, name)
		}
	}
	return local, nil
}

// resolveInput finds one declared input's value, in order of authority.
//
// A fixed value beats the call site's wiring, which beats a value the caller
// already resolved, which beats the environment, which beats the declared
// default. Nothing reads the surrounding scope by name: an unwired input is
// undefined.
// own is the request's inputs resolved so far, which is what a value or a
// default reads. Not the caller's scope: a request receives only its declared
// inputs, and reading past them lets a name nobody wired reach it, and makes a
// default disagree with the value the call site actually supplied.
func (b *Builder) resolveInput(
	name string, decl config.InputDecl, wired config.Expr, scope, own, supplied eval.Scope,
) (any, error) {
	switch {
	case !decl.Value.IsZero():
		return b.evalInput(name, decl.Value, own)

	case !wired.IsZero():
		v, err := b.cache.Eval(string(wired), scope)
		if err != nil {
			return nil, fmt.Errorf("input %q: %w", name, err)
		}
		return v, nil

	case supplied != nil && supplied[name] != nil:
		return supplied[name], nil

	// An unset variable falls through to the default below; only required
	// makes it an error.
	case decl.Env != "":
		if v, ok := os.LookupEnv(decl.Env); ok {
			return v, nil
		}
		if decl.Required {
			return nil, fmt.Errorf("input %q needs environment variable %s, which is not set", name, decl.Env)
		}
		if decl.Default.IsZero() {
			return "", nil
		}
		return b.evalInput(name, decl.Default, own)

	case !decl.Default.IsZero():
		return b.evalInput(name, decl.Default, own)

	default:
		return nil, nil
	}
}

func (b *Builder) evalInput(name string, v config.Value, scope eval.Scope) (any, error) {
	out, err := b.valueOf(v, scope)
	if err != nil {
		return nil, fmt.Errorf("input %q: %w", name, err)
	}
	return out, nil
}

// isBlank reports whether a resolved value counts as absent.
func isBlank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	default:
		return false
	}
}

// valueOf resolves a config value that may be a literal or an expression.
func (b *Builder) valueOf(v config.Value, scope eval.Scope) (any, error) {
	if !v.IsExpr() {
		return v.Literal, nil
	}
	return b.cache.Eval(string(v.Expr), scope)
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
		if base != nil && sameOrigin(base, parsed) {
			return parsed, true, nil
		}
		return parsed, false, nil
	}

	base := b.baseURL()
	if base == nil {
		return nil, false, fmt.Errorf(
			"path %q is relative but no base_url is configured", rawPath)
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

// sameOrigin compares scheme, host and port.
func sameOrigin(a, c *url.URL) bool {
	return strings.EqualFold(a.Scheme, c.Scheme) && strings.EqualFold(a.Host, c.Host)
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
// must reach the upstream as JSON true, and `newid = "{{ vmid }}"` as a JSON
// number, not as the strings "true" and "146".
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

// attachCredentials puts configured credentials onto the request.
//
// The default rule is the security-relevant one: credentials attach only to
// requests that resolved against the base URL. A request written against some
// other host receives nothing unless it names credentials explicitly, so a
// token cannot walk to a third party because someone added a request against a
// public API.
func (b *Builder) attachCredentials(built *Built, r *config.Request, relative bool, scope eval.Scope) error {
	if b.global == nil {
		return nil
	}

	wanted := r.Send.Credential
	explicit := wanted != nil

	for i := range b.global.Credential {
		c := &b.global.Credential[i]

		switch {
		case explicit:
			if !slices.Contains(wanted, c.Name) {
				continue
			}
		case !relative:
			// Absolute URL on another host, and nothing named explicitly.
			continue
		}

		value, err := b.credentialValue(c, scope)
		if err != nil {
			return err
		}
		if value == "" {
			continue
		}

		if err := applyCredential(built, c, value); err != nil {
			return err
		}
		built.Credentials = append(built.Credentials, c.Name)
	}
	return nil
}

// credentialValue renders what actually gets sent for a credential.
func (b *Builder) credentialValue(c *config.Credential, scope eval.Scope) (string, error) {
	if c.Value.IsZero() {
		// No wrapping configured: send the raw secret.
		return b.credentials[c.Name], nil
	}
	rendered, err := b.cache.EvalString(string(c.Value), scope)
	if err != nil {
		return "", fmt.Errorf("credential %q: %w", c.Name, err)
	}
	return rendered, nil
}

// applyCredential places a rendered credential where its config says.
func applyCredential(built *Built, c *config.Credential, value string) error {
	switch c.Attach {
	case config.AttachHeader:
		built.Header.Set(c.Header, value)
	case config.AttachCookie:
		appendCookie(built.Header, c.Cookie, value)
	case config.AttachQuery:
		parsed, err := url.Parse(built.URL)
		if err != nil {
			return fmt.Errorf("credential %q: %w", c.Name, err)
		}
		q := parsed.Query()
		q.Set(c.Query, value)
		parsed.RawQuery = q.Encode()
		built.URL = parsed.String()
	default:
		return fmt.Errorf("credential %q has unknown attach %q", c.Name, c.Attach)
	}
	return nil
}

// appendCookie adds one cookie without dropping any already set.
func appendCookie(h http.Header, name, value string) {
	cookie := name + "=" + value
	if existing := h.Get("Cookie"); existing != "" {
		h.Set("Cookie", existing+"; "+cookie)
		return
	}
	h.Set("Cookie", cookie)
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
