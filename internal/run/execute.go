package run

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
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
	// MinPollInterval is the shortest wait klyft will honour, so no config can
	// turn a poll loop into a denial of service against its own upstream.
	MinPollInterval = time.Millisecond
	// DefaultPollTimeout bounds how long klyft waits for an operation.
	DefaultPollTimeout = 5 * time.Minute
	// maxBodyBytes caps how much of a response klyft will read, so a runaway
	// upstream cannot exhaust memory.
	maxBodyBytes = 32 << 20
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
}

// Executor performs built requests against an upstream.
type Executor struct {
	builder *Builder
	cache   *eval.Cache
	global  *config.Global
	lookup  func(id string) *config.Request

	// clients are memoised per TLS setting, because a config may legitimately
	// mix a self-signed upstream with a public API and each needs its own
	// transport.
	verifying *http.Client
	skipping  *http.Client

	// now and sleep are injectable so tests need no real clock.
	now   func() time.Time
	sleep func(context.Context, time.Duration) error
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
		verifying: &http.Client{},
		skipping: &http.Client{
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

// Do runs one request to completion, polling if it is async.
func (e *Executor) Do(
	ctx context.Context, r *config.Request, wiring map[string]config.Expr, scope eval.Scope,
) *Result {
	start := e.now()
	res := &Result{Outputs: map[string]any{}}

	disabled, err := e.cache.EvalBool(string(r.Disabled), scope)
	if err != nil {
		return e.fail(res, start, "evaluating disabled: %v", err)
	}
	if disabled {
		res.Outcome = OutcomeSkipped
		res.Message = "disabled"
		res.Elapsed = e.now().Sub(start)
		return res
	}

	built, err := e.builder.Build(r, wiring, scope)
	if err != nil {
		// Not an error: the value simply is not chosen yet. Skipping is what
		// keeps the chain running end to end and the page rendering.
		if errors.Is(err, ErrMissingRequired) {
			res.Outcome = OutcomeSkipped
			res.Message = err.Error()
			res.Elapsed = e.now().Sub(start)
			return res
		}
		return e.fail(res, start, "%v", err)
	}

	body, status, err := e.send(ctx, built, r.Send.Timeout.Or(e.defaultTimeout()))
	if err != nil {
		return e.fail(res, start, "%v", err)
	}
	res.Status = status

	local := cloneScope(scope)
	local[config.BuiltinResponse] = responseValue(body, status)

	// The request's own declared inputs, laid over the caller's scope. A request
	// says what it reads; its success condition, its outputs and its poll block
	// are all part of it, so they see those names rather than having to hope the
	// caller spelled them the same way.
	for name, v := range built.Inputs {
		if name == config.BuiltinCredential {
			continue
		}
		local[name] = v
	}

	ok, err := e.succeeded(r.Send.Success, local, status)
	if err != nil {
		return e.fail(res, start, "%v", err)
	}
	if !ok {
		res.Outcome = OutcomeFailed
		res.Message = upstreamMessage(body, status)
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

	// A floor rather than just a default, because a config asking for "0s" would
	// otherwise hammer the upstream as fast as it can answer. The deadline still
	// bounds the loop, but exhausting it in a millisecond is not a wait.
	interval := max(p.Interval.Or(DefaultPollInterval), MinPollInterval)
	deadline := e.now().Add(p.Timeout.Or(DefaultPollTimeout))

	for {
		if e.now().After(deadline) {
			res.Outcome = OutcomeTimedOut
			res.Message = fmt.Sprintf("stopped waiting after %s; the operation may still be running upstream",
				p.Timeout.Or(DefaultPollTimeout))
			return nil
		}

		if err := e.sleep(ctx, interval); err != nil {
			return err
		}

		built, err := e.builder.Build(target, p.Input, scope)
		if err != nil {
			return fmt.Errorf("building poll request: %w", err)
		}

		body, status, err := e.send(ctx, built, target.Send.Timeout.Or(e.defaultTimeout()))
		if err != nil {
			return fmt.Errorf("polling: %w", err)
		}
		res.Polls++

		pollScope := cloneScope(scope)
		pollScope[config.BuiltinPoll] = pollValue(target, body, status, e.cache)

		done, err := e.cache.EvalBool(string(p.Until), pollScope)
		if err != nil {
			return fmt.Errorf("poll until: %w", err)
		}
		if !done {
			continue
		}

		// Finished. Whether it worked is a separate question.
		succeeded := true
		if !p.Success.IsZero() {
			succeeded, err = e.cache.EvalBool(string(p.Success), pollScope)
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
		if !p.Error.IsZero() {
			if msg, err := e.cache.EvalString(string(p.Error), pollScope); err == nil && msg != "" {
				res.Message = msg
			}
		}
		return nil
	}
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

// collectOutputs evaluates a request's declared outputs.
//
// An output whose expression resolves to nothing leaves the name unset rather
// than failing the request. The error surfaces where the value is consumed,
// which is where it means something.
func (e *Executor) collectOutputs(r *config.Request, scope eval.Scope, res *Result) error {
	for name, expr := range r.Output {
		v, err := e.cache.Eval(string(expr), scope)
		if err != nil {
			return fmt.Errorf("output %q: %w", name, err)
		}
		if v == nil {
			continue
		}
		res.Outputs[name] = v
	}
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

// upstreamMessage extracts something worth showing from a failed response.
//
// Upstream errors name the exact permission or constraint that failed, which is
// usually all a reader needs, so klyft passes them through rather than
// paraphrasing.
func upstreamMessage(body []byte, status int) string {
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err == nil {
		for _, key := range []string{"message", "error", "errors", "detail"} {
			if v, ok := decoded[key]; ok && v != nil {
				return fmt.Sprintf("%d: %s", status, eval.Stringify(v))
			}
		}
	}

	text := string(body)
	const maxInline = 300
	if len(text) > maxInline {
		text = text[:maxInline] + "..."
	}
	if text == "" {
		return strconv.Itoa(status)
	}
	return fmt.Sprintf("%d: %s", status, text)
}

// cloneScope copies a scope so a request cannot alter its caller's state.
func cloneScope(s eval.Scope) eval.Scope {
	out := make(eval.Scope, len(s)+2)
	for k, v := range s {
		out[k] = v
	}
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
