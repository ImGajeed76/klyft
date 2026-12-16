package run

import (
	"context"
	"crypto/tls"
	"errors"
	"maps"
	"net/http"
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
	// MinPollInterval is the shortest wait klyft will honour.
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

// Outcome is how a request ended.
type Outcome string

const (
	// OutcomeOK means the request succeeded.
	OutcomeOK Outcome = "ok"
	// OutcomeFailed means it ran and the result was not a success.
	OutcomeFailed Outcome = "failed"
	// OutcomePartial records a chain with both successes and failures.
	OutcomePartial Outcome = "partial failure"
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
	// Disabled distinguishes a deliberate opt-out from a required input
	// that has not resolved yet. Both have OutcomeSkipped.
	Disabled bool
	// Defaulted records the inputs that used expression defaults when
	// evaluating a collection request's opt-out. Never retain their values.
	Defaulted map[string]bool
	// Status is the HTTP status code, or 0 when no response was received.
	Status int
	// Outputs are the values the request declared, ready to merge into the
	// caller's state.
	Outputs map[string]any
	// A redacted output can be shown as such, but must never be handed
	// to the user as an exact copy of a newly issued value.
	redactedOutputs []string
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
	// Submitting makes missing required inputs errors instead of waiting for user input.
	Submitting bool
	builder    *Builder
	cache      *eval.Cache
	global     *config.Global
	lookup     func(id string) *config.Request

	// Diagnostics mask both lists. Only secrets must be removed from data:
	// a visible username can also be a perfectly valid project or item ID.
	secrets   []string
	usernames []string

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

	// Warn, when set, receives anything klyft had to work around while running
	// a request, so a config author is told rather than left with the fallback.
	//
	// A callback rather than a logger, the same way Describe is: this package
	// has none of its own, and a caller without one loses only the message. The
	// shape is slog's, so a server passes its own Warn straight in.
	Warn func(msg string, args ...any)
}

// NewExecutor builds an executor. lookup resolves a request id, which is how a
// poll block reaches the request it polls with.
func NewExecutor(
	global *config.Global, cache *eval.Cache, credentials map[string]string,
	lookup func(id string) *config.Request,
) *Executor {
	e := &Executor{
		builder:   NewBuilder(global, cache, credentials),
		cache:     cache,
		global:    global,
		lookup:    lookup,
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
	e.maskCredentials(credentials)
	e.builder.noteSecret = e.noteSecret
	return e
}

// Do runs one request to completion, polling if it is async.
func (e *Executor) Do(
	ctx context.Context, r *config.Request, wiring map[string]config.Expr, scope eval.Scope,
) *Result {
	var defaults map[string]bool
	if !e.Submitting && !r.Disabled.IsZero() {
		defaults = make(map[string]bool)
	}
	res := e.run(ctx, r,
		func() (eval.Scope, error) { return e.builder.resolveInputs(r, wiring, scope, nil, defaults) },
		func(local eval.Scope) (*Built, error) { return e.builder.buildWith(r, local) })
	if res.Disabled {
		res.Defaulted = defaults
	}
	return res
}

// DoSupplied runs a request whose inputs are already values rather than
// expressions. See [Builder.BuildSupplied].
func (e *Executor) DoSupplied(ctx context.Context, r *config.Request, inputs eval.Scope) *Result {
	return e.run(ctx, r,
		func() (eval.Scope, error) { return e.builder.resolveInputs(r, nil, inputs, inputs, nil) },
		func(local eval.Scope) (*Built, error) { return e.builder.buildWith(r, local) })
}

// run scrubs every credential from a request's diagnostic message.
//
// A message reaches the journal and the browser's storage, and a credential
// attached to the query string is part of the URL, which lands in a transport
// error twice over: once in klyft's own wording and once inside the *url.Error
// underneath it. Scrubbing the values is the only thing that catches both, and
// it covers an upstream that echoes a key back in its error body too.
func (e *Executor) run(
	ctx context.Context, r *config.Request,
	inputs func() (eval.Scope, error), build func(eval.Scope) (*Built, error),
) *Result {
	res := e.execute(ctx, r, inputs, build)
	res.Message = e.redact(res.Message)
	return res
}

func (e *Executor) execute(
	ctx context.Context, r *config.Request,
	inputs func() (eval.Scope, error), build func(eval.Scope) (*Built, error),
) *Result {
	start := e.now()
	res := &Result{Outputs: map[string]any{}}

	resolved, local, stop := e.settle(r, start, res, inputs)
	if stop != nil {
		if e.Submitting && stop.Outcome == OutcomeSkipped {
			stop.Title = e.availableTitle(r, local)
		}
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

	putResponse(local, body, status)

	// Described again now the response is in scope, and before the failure
	// paths below: a run that went wrong is the one somebody most wants named.
	e.describe(r, local, res)

	ok, err := e.succeeded(r.Response.Success, local, status)
	if err != nil {
		return e.fail(res, start, "%v", err)
	}
	if !ok {
		res.Outcome = OutcomeFailed
		res.Message = shorten(e.redact(e.failureMessage(r, local, body, status)))
		res.Elapsed = e.now().Sub(start)
		return res
	}

	if r.Poll != nil {
		if err := e.poll(ctx, r, local, res); err != nil {
			return e.fail(res, start, "%v", err)
		}
		e.describe(r, local, res)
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

// failureMessage is what the run panel shows for a failed request.
//
// The config's own `error` wins, because only it knows which part of a failure
// body means something. Without one, the whole body.
func (e *Executor) failureMessage(
	r *config.Request, scope eval.Scope, body []byte, status int,
) string {
	if text := e.configMessage(r.Response.Error, scope); text != "" {
		return statusMessage(status, text)
	}
	return statusMessage(status, string(body))
}

// configMessage resolves an `error` expression, or returns empty and says why.
//
// Both places that have one resolve it here. An expression that fails or comes
// out empty falls back rather than replacing a real message with nothing, and
// the author is told: otherwise they see the wording they wrote the expression
// to replace, with nothing to go on.
func (e *Executor) configMessage(expr config.Expr, scope eval.Scope) string {
	if expr.IsZero() {
		return ""
	}
	text, err := e.cache.EvalString(string(expr), scope)
	switch {
	case err != nil:
		e.warn("error message could not be evaluated, falling back",
			"expr", string(expr), "error", err)
	case text == "":
		e.warn("error message came out empty, falling back", "expr", string(expr))
	}
	return text
}

// warn reports something klyft worked around, scrubbed.
//
// A warning is something klyft records, so the same rule applies to it as to a
// run's message. It is not theoretical: expr puts the offending value into its
// error text, so an upstream that echoes a credential back and a config that
// coerces that field hand the credential to this function inside an error.
//
// Here rather than at each call site, because every previous leak was a rule
// written twice with one copy missing it.
func (e *Executor) warn(msg string, args ...any) {
	if e.Warn == nil {
		return
	}
	for i, a := range args {
		switch v := a.(type) {
		case string:
			args[i] = e.redact(v)
		case error:
			// Stringified, since an error cannot be scrubbed while it stays one.
			args[i] = e.redact(v.Error())
		}
	}
	e.Warn(e.redact(msg), args...)
}

func (e *Executor) lookupRequest(id string) *config.Request {
	if e.lookup == nil {
		return nil
	}
	return e.lookup(id)
}

// After input resolution fails, only the request's constants are known.
// Missing names evaluate to nil, so testing mode != 'x' without mode would
// turn an input error into a skip and let the submit chain continue.
func (e *Executor) disabledByConstants(disabled config.Expr, constants eval.Scope) bool {
	if disabled.IsZero() {
		return false
	}
	t, err := e.cache.Get(string(disabled))
	if err != nil {
		return false
	}
	for _, name := range t.Deps() {
		if _, known := constants[name]; !known {
			return false
		}
	}
	off, err := t.EvalBool(constants)
	return err == nil && off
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
	r *config.Request, start time.Time, res *Result,
	inputs func() (eval.Scope, error),
) (resolved, local eval.Scope, stop *Result) {
	resolved, err := inputs()
	if err != nil {
		constants := e.global.LocalScope(r.Constants)
		if e.disabledByConstants(r.Disabled, constants) {
			res.Disabled = true
			return nil, constants, e.skip(res, start, "This request was disabled for this run.")
		}
		// Not an error: the value simply is not chosen yet. Skipping is what
		// keeps the chain running end to end and the page rendering.
		if !e.Submitting && errors.Is(err, ErrMissingRequired) {
			return nil, nil, e.skip(res, start, err.Error())
		}
		return nil, nil, e.fail(res, start, "%v", err)
	}

	// The request's own declared inputs, laid over the caller's scope. A request
	// says what it reads; its success condition, its outputs and its poll block
	// are all part of it, so they see those names rather than having to hope the
	// caller spelled them the same way.
	local = withInputs(nil, resolved)

	off, err := e.cache.EvalBool(string(r.Disabled), local)
	if err != nil {
		return nil, nil, e.fail(res, start, "evaluating disabled: %v", err)
	}
	if off {
		res.Disabled = true
		return nil, local, e.skip(res, start, "This request was disabled for this run.")
	}
	return resolved, local, nil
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
