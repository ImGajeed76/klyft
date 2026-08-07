package run

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// Defaults for settings a config need not state.
const (
	// DefaultTimeout bounds a single HTTP call.
	DefaultTimeout = 30 * time.Second
	// DefaultPollInterval is the wait between poll attempts.
	DefaultPollInterval = 2 * time.Second
	// MinPollInterval is the shortest wait klyft will honour, so "0s" still waits.
	MinPollInterval = time.Millisecond
	// DefaultPollTimeout bounds how long klyft waits for an operation.
	DefaultPollTimeout = 5 * time.Minute
	// MaxPollBackoff is how far apart attempts drift once an upstream stops
	// answering, unless the config asked for a longer interval than this.
	MaxPollBackoff = 30 * time.Second
	// maxBackoffDoublings caps the growth at 64 times the configured interval.
	maxBackoffDoublings = 6
	// maxBodyBytes caps how much of a response klyft will read, so a runaway
	// upstream cannot exhaust memory.
	maxBodyBytes = 32 << 20
	// maxRedirects is Go's own default.
	maxRedirects = 10
)

// fieldStatus is the name expressions read an HTTP status code under.
const fieldStatus = "status"

// Outcome is how a request ended.
type Outcome string

const (
	// OutcomeOK means the request succeeded.
	OutcomeOK Outcome = "ok"
	// OutcomeFailed means it ran and the result was not a success.
	OutcomeFailed Outcome = "failed"
	// OutcomeTimedOut means klyft stopped waiting. The operation may well still
	// be running upstream, which is why this is not called "cancelled".
	OutcomeTimedOut Outcome = "timed out"
	// OutcomeSkipped means the request was disabled or missing a required value.
	OutcomeSkipped Outcome = "skipped"
	// OutcomeError means the request could not be made or understood.
	OutcomeError Outcome = "error"
)

// Result is what one request produced.
type Result struct {
	Outcome Outcome
	// Status is the HTTP status code, or 0 when no response was received.
	Status int
	// Outputs are the values the request declared, ready to merge into the
	// caller's state.
	Outputs map[string]any
	// Message explains a failure in the upstream's own words where possible.
	Message string
	// Polls counts how many times klyft asked whether the operation had
	// finished, so the run panel can show that it waited rather than hung.
	Polls int
	// Elapsed is how long the whole thing took, polling included.
	Elapsed time.Duration

	// Title is what to call this run, from the request's meta block. Empty when
	// the config said nothing, and the caller falls back to the request id.
	Title string
	// Details are the rest of the meta pairs, in the order the config wrote them.
	Details []Detail
}

// Detail is one thing a config chose to record about a run.
//
// Tagged because it goes to the browser as-is. A slice rather than an object,
// so the config's order survives: encoding/json sorts a map's keys.
type Detail struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Executor performs built requests against an upstream.
type Executor struct {
	builder *Builder
	cache   *eval.Cache
	global  *config.Global
	lookup  func(id string) *config.Request

	// secrets are the credential values, kept so they can be scrubbed back out
	// of anything klyft reports. See redact.
	secrets []string

	// clients are memoised per TLS setting, because a config may legitimately
	// mix a self-signed upstream with a public API and each needs its own
	// transport.
	verifying *http.Client
	skipping  *http.Client

	// now and sleep are injectable so tests need no real clock.
	now   func() time.Time
	sleep func(context.Context, time.Duration) error

	// Describe, when set, receives a run's meta as soon as it renders, and again
	// once the response adds to it.
	//
	// Without it the description only arrives in the returned Result, so a
	// long-running request stays labelled with its id until it finishes.
	//
	// Called from the goroutine running the request, never concurrently with
	// itself for one executor.
	Describe func(title string, details []Detail)
}

// NewExecutor builds an executor. lookup resolves a request id, which is how a
// poll block reaches the request it polls with.
func NewExecutor(
	global *config.Global, cache *eval.Cache, credentials map[string]string,
	lookup func(id string) *config.Request,
) *Executor {
	return &Executor{
		builder:   NewBuilder(global, cache, credentials),
		cache:     cache,
		global:    global,
		lookup:    lookup,
		secrets:   secretValues(credentials),
		verifying: &http.Client{CheckRedirect: refuseCrossHostRedirect},
		skipping: &http.Client{
			CheckRedirect: refuseCrossHostRedirect,
			Transport: &http.Transport{
				// Only ever used for requests whose config explicitly turned
				// verification off, which a homelab with a self-signed
				// certificate needs and which klyft records in the run.
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // opt-in per config, see tls_verify
			},
		},
		now:   time.Now,
		sleep: sleepCtx,
	}
}

// refuseCrossHostRedirect keeps a request on the origin the builder approved.
//
// Credentials are attached only to requests resolving against the base URL, and
// that is decided once at build time. A redirect is the only way the bytes can
// leave. Go drops Authorization and Cookie across origins by itself, but
// `attach = "header"` takes any name, and X-Api-Token is not on Go's list.
//
// The scheme matters as well as the host. An https to http hop keeps the host,
// so Go does not see a domain change and keeps the header, and the token would
// go out in clear text. An upgrade the other way is allowed: a server that
// enforces TLS redirects that way, and arriving on https is not a leak.
func refuseCrossHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	// Go applies its ten-hop cap only when CheckRedirect is nil, so a custom one
	// has to carry it or an upstream can bounce a request against itself until
	// the send timeout.
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}

	from := via[0].URL
	switch {
	case !strings.EqualFold(from.Host, req.URL.Host):
		return refusedRedirect(from, req.URL, "off the host it was pointed at")
	case strings.EqualFold(from.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https"):
		return refusedRedirect(from, req.URL, "from https down to plain HTTP")
	}
	return nil
}

func refusedRedirect(from, to *url.URL, why string) error {
	return fmt.Errorf("refused a redirect from %s://%s to %s://%s: klyft does not follow a redirect %s",
		from.Scheme, from.Host, to.Scheme, to.Host, why)
}

// Do runs one request to completion, polling if it is async.
func (e *Executor) Do(
	ctx context.Context, r *config.Request, wiring map[string]config.Expr, scope eval.Scope,
) *Result {
	return e.run(ctx, r, scope,
		func() (eval.Scope, error) { return e.builder.resolveInputs(r, wiring, scope, nil) },
		func(local eval.Scope) (*Built, error) { return e.builder.buildWith(r, local) })
}

// DoSupplied runs a request whose inputs are already values rather than
// expressions. See [Builder.BuildSupplied].
func (e *Executor) DoSupplied(ctx context.Context, r *config.Request, inputs eval.Scope) *Result {
	return e.run(ctx, r, inputs,
		func() (eval.Scope, error) { return e.builder.resolveInputs(r, nil, inputs, inputs) },
		func(local eval.Scope) (*Built, error) { return e.builder.buildWith(r, local) })
}

// run reports what one request did, with every credential value scrubbed out.
//
// A message reaches the journal and the browser's storage, and a credential
// attached to the query string is part of the URL, which lands in a transport
// error twice over: once in klyft's own wording and once inside the *url.Error
// underneath it. Scrubbing the values is the only thing that catches both, and
// it covers an upstream that echoes a key back in its error body too.
func (e *Executor) run(
	ctx context.Context, r *config.Request, scope eval.Scope,
	inputs func() (eval.Scope, error), build func(eval.Scope) (*Built, error),
) *Result {
	res := e.execute(ctx, r, scope, inputs, build)
	res.Message = e.redact(res.Message)
	return res
}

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

func (e *Executor) execute(
	ctx context.Context, r *config.Request, scope eval.Scope,
	inputs func() (eval.Scope, error), build func(eval.Scope) (*Built, error),
) *Result {
	start := e.now()
	res := &Result{Outputs: map[string]any{}}

	resolved, local, stop := e.settle(r, scope, start, res, inputs)
	if stop != nil {
		return stop
	}

	built, err := build(resolved)
	if err != nil {
		return e.fail(res, start, "%v", err)
	}

	// Described before the request is sent, so a run is labelled while it is
	// still running rather than only once it is over. Anything reading the
	// response cannot render yet and is filled in by the second pass below.
	e.describe(r, local, res)

	body, status, err := e.send(ctx, built, r.Send.Timeout.Or(e.defaultTimeout()))
	if err != nil {
		return e.fail(res, start, "%v", err)
	}
	res.Status = status

	local[config.BuiltinResponse] = responseValue(body, status)

	// Described again now the response is in scope, and before the failure
	// paths below: a run that went wrong is the one somebody most wants named.
	e.describe(r, local, res)

	ok, err := e.succeeded(r.Send.Success, local, status)
	if err != nil {
		return e.fail(res, start, "%v", err)
	}
	if !ok {
		res.Outcome = OutcomeFailed
		res.Message = shorten(e.redact(upstreamMessage(body, status)))
		res.Elapsed = e.now().Sub(start)
		return res
	}

	if r.Send.Poll != nil {
		if err := e.poll(ctx, r, local, res); err != nil {
			return e.fail(res, start, "%v", err)
		}
		if res.Outcome != OutcomeOK {
			res.Elapsed = e.now().Sub(start)
			return res
		}
	}

	if err := e.collectOutputs(r, local, res); err != nil {
		return e.fail(res, start, "%v", err)
	}

	res.Outcome = OutcomeOK
	res.Elapsed = e.now().Sub(start)
	return res
}

// poll waits for an operation that outlives its response.
//
// Reaching the timeout stops waiting; it does not cancel anything upstream,
// which is why the outcome is "timed out" and never "cancelled".
func (e *Executor) poll(ctx context.Context, r *config.Request, scope eval.Scope, res *Result) error {
	p := r.Send.Poll

	target := e.lookupRequest(p.Use)
	if target == nil {
		return fmt.Errorf("poll uses request %q, which is not loaded", p.Use)
	}

	interval := max(p.Interval.Or(DefaultPollInterval), MinPollInterval)
	timeout := p.Timeout.Or(DefaultPollTimeout)
	deadline := e.now().Add(timeout)

	// lastErr lets a timed-out wait name the failure; fails drives the backoff.
	var lastErr error
	fails := 0

	for {
		if e.now().After(deadline) {
			res.Outcome = OutcomeTimedOut
			res.Message = fmt.Sprintf(
				"stopped waiting after %s; the operation may still be running upstream", timeout)
			if lastErr != nil {
				res.Message += ", and the last attempt failed: " + lastErr.Error()
			}
			return nil
		}

		if err := e.sleep(ctx, backoffFor(interval, fails)); err != nil {
			return err
		}

		built, err := e.builder.Build(target, p.Input, scope)
		if err != nil {
			return fmt.Errorf("building poll request: %w", err)
		}

		res.Polls++
		body, status, err := e.send(ctx, built, target.Send.Timeout.Or(e.defaultTimeout()))
		if err != nil {
			// A failed attempt is not an answer; the deadline is what stops the
			// waiting.
			lastErr = err
			fails++
			continue
		}
		lastErr, fails = nil, 0

		pollScope := cloneScope(scope)
		pollScope[config.BuiltinPoll] = pollValue(target, body, status, e.cache)

		done, err := e.cache.EvalBool(string(p.Until), pollScope)
		if err != nil {
			return fmt.Errorf("poll until: %w", err)
		}
		if !done {
			continue
		}
		return e.pollFinished(p, pollScope, res)
	}
}

// pollFinished sets the outcome once until says the operation is over.
// Whether it worked is a separate question, which is what success answers.
func (e *Executor) pollFinished(p *config.Poll, scope eval.Scope, res *Result) error {
	succeeded := true
	if !p.Success.IsZero() {
		var err error
		succeeded, err = e.cache.EvalBool(string(p.Success), scope)
		if err != nil {
			return fmt.Errorf("poll success: %w", err)
		}
	}
	if succeeded {
		res.Outcome = OutcomeOK
		return nil
	}

	res.Outcome = OutcomeFailed
	res.Message = "the operation finished unsuccessfully"
	// Prefer the config author's message. Keep the default when the expression
	// fails or yields nothing.
	if !p.Error.IsZero() {
		if msg, err := e.cache.EvalString(string(p.Error), scope); err == nil && msg != "" {
			res.Message = msg
		}
	}
	return nil
}

// backoffFor is how long to wait before the next attempt.
//
// Consecutive failures space attempts out, up to MaxPollBackoff. One answer
// puts the configured interval straight back.
func backoffFor(interval time.Duration, fails int) time.Duration {
	if fails <= 0 {
		return interval
	}
	wait := min(interval*(1<<min(fails, maxBackoffDoublings)), MaxPollBackoff)
	// Never below the interval the config asked for. Capping alone would make a
	// slow poll faster the moment it started failing, which is backwards.
	return max(wait, interval)
}

// pollValue exposes the poll request's declared outputs plus its raw response,
// so an until condition can read either.
func pollValue(target *config.Request, body []byte, status int, cache *eval.Cache) map[string]any {
	resp := responseValue(body, status)

	out := map[string]any{config.BuiltinResponse: resp, fieldStatus: status}
	inner := eval.Scope{config.BuiltinResponse: resp}
	for name, expr := range target.Output {
		v, err := cache.Eval(string(expr), inner)
		if err != nil {
			continue
		}
		out[name] = v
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
	// Built aside and assigned only once every expression has evaluated. Writing
	// into the result as it goes leaves a failed request carrying whichever
	// outputs happened to be reached first, and the order is Go's map iteration,
	// so the same failure produces a different scope on the next page load.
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

// succeeded decides whether a response counts as working.
func (e *Executor) succeeded(success config.Expr, scope eval.Scope, status int) (bool, error) {
	if success.IsZero() {
		return status >= 200 && status < 400, nil
	}
	ok, err := e.cache.EvalBool(string(success), scope)
	if err != nil {
		return false, fmt.Errorf("success: %w", err)
	}
	return ok, nil
}

// send performs one HTTP call and reads its body.
func (e *Executor) send(ctx context.Context, built *Built, timeout time.Duration) ([]byte, int, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := built.HTTPRequest()
	if err != nil {
		return nil, 0, err
	}
	req = req.WithContext(callCtx)

	client := e.verifying
	if !built.TLSVerify {
		client = e.skipping
	}

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, 0, fmt.Errorf("no response within %s", timeout)
		}
		return nil, 0, fmt.Errorf("%s %s: %w", built.Method, built.URL, err)
	}
	//nolint:errcheck // the body has already been read; a close failure changes nothing
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("reading response: %w", err)
	}
	return body, resp.StatusCode, nil
}

func (e *Executor) defaultTimeout() time.Duration {
	if e.global != nil {
		return e.global.API.Timeout.Or(DefaultTimeout)
	}
	return DefaultTimeout
}

func (e *Executor) lookupRequest(id string) *config.Request {
	if e.lookup == nil {
		return nil
	}
	return e.lookup(id)
}

func (e *Executor) fail(res *Result, start time.Time, format string, args ...any) *Result {
	res.Outcome = OutcomeError
	res.Message = fmt.Sprintf(format, args...)
	res.Elapsed = e.now().Sub(start)
	return res
}

// responseValue turns a response body into something expressions can read.
//
// A body that is not JSON is exposed as text rather than being an error, since
// plenty of APIs answer errors in HTML and a config should be able to say so.
func responseValue(body []byte, status int) any {
	var decoded any
	if err := json.Unmarshal(body, &decoded); err == nil {
		if m, ok := decoded.(map[string]any); ok {
			// Give expressions a status alongside the body without shadowing a
			// field the upstream actually returned.
			if _, taken := m[fieldStatus]; !taken {
				m[fieldStatus] = status
			}
			return m
		}
		return decoded
	}
	return string(body)
}

// upstreamFieldMessage is the key an API most often puts its error in. Named
// because the tests build fixtures around the same field.
const upstreamFieldMessage = "message"

// upstreamMessage extracts something worth showing from a failed response.
//
// Upstream errors name the exact permission or constraint that failed, which is
// usually all a reader needs, so klyft passes them through rather than
// paraphrasing.
func upstreamMessage(body []byte, status int) string {
	text := ""
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err == nil {
		for _, key := range []string{upstreamFieldMessage, "error", "errors", "detail"} {
			if v, ok := decoded[key]; ok && v != nil {
				text = eval.Stringify(v)
				break
			}
		}
	}
	if text == "" {
		text = string(body)
	}

	if text == "" {
		return strconv.Itoa(status)
	}
	return fmt.Sprintf("%d: %s", status, text)
}

// shorten caps a message for the run panel.
//
// Always applied after scrubbing, never before: cutting first can land inside a
// credential the upstream echoed back, leaving a prefix that no longer matches
// anything to scrub.
func shorten(text string) string {
	const maxInline = 300
	if len(text) > maxInline {
		return text[:maxInline] + "..."
	}
	return text
}

// settle resolves a request's inputs and answers `disabled` from them, before
// anything touches the wire.
//
// That order because `disabled` is scope-checked at load against the request's
// own declarations, so it cannot be read any earlier; and because a request the
// config turned off must not be able to fail on a path, a body or an input it
// was never going to use.
//
// Returns a result when nothing more should happen, which is ordinary rather
// than a failure: a value nobody has chosen yet, or a request turned off.
func (e *Executor) settle(
	r *config.Request, scope eval.Scope, start time.Time, res *Result,
	inputs func() (eval.Scope, error),
) (resolved, local eval.Scope, stop *Result) {
	resolved, err := inputs()
	if err != nil {
		// Asked without them. A condition that does read one cannot be answered,
		// and falls through to the error below.
		if off, offErr := e.cache.EvalBool(string(r.Disabled), scope); offErr == nil && off {
			return nil, nil, e.skip(res, start, "disabled")
		}
		// Not an error: the value simply is not chosen yet. Skipping is what
		// keeps the chain running end to end and the page rendering.
		if errors.Is(err, ErrMissingRequired) {
			return nil, nil, e.skip(res, start, err.Error())
		}
		return nil, nil, e.fail(res, start, "%v", err)
	}

	// The request's own declared inputs, laid over the caller's scope. A request
	// says what it reads; its success condition, its outputs and its poll block
	// are all part of it, so they see those names rather than having to hope the
	// caller spelled them the same way.
	local = cloneScope(scope)
	for name, v := range resolved {
		if name == config.BuiltinCredential {
			continue
		}
		local[name] = v
	}

	off, err := e.cache.EvalBool(string(r.Disabled), local)
	if err != nil {
		return nil, nil, e.fail(res, start, "evaluating disabled: %v", err)
	}
	if off {
		return nil, nil, e.skip(res, start, "disabled")
	}
	return resolved, local, nil
}

// skip ends a run that deliberately did nothing.
func (e *Executor) skip(res *Result, start time.Time, msg string) *Result {
	res.Outcome = OutcomeSkipped
	res.Message = msg
	res.Elapsed = e.now().Sub(start)
	return res
}

// cloneScope copies a scope so a request cannot alter its caller's state.
func cloneScope(s eval.Scope) eval.Scope {
	out := make(eval.Scope, len(s)+2)
	maps.Copy(out, s)
	return out
}

// sleepCtx waits, but gives up if the context is cancelled first.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
