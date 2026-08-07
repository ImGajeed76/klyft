package run

import (
	"context"
	"fmt"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// Polling: what klyft does for a request whose operation outlives its response.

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

		inputs, err := e.builder.resolveInputs(target, p.Input, scope, nil)
		if err != nil {
			return fmt.Errorf("building poll request: %w", err)
		}
		built, err := e.builder.buildWith(target, inputs)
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
		pollScope[config.BuiltinPoll] = pollValue(target, inputs, body, status, e.cache)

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
//
// Its outputs are evaluated over its own resolved inputs as well as the
// response, which is what they are scope-checked against at load and what they
// see when the same request is run directly. Handing them the response alone
// made an output reading an input read nothing here and something there.
func pollValue(
	target *config.Request, inputs eval.Scope, body []byte, status int, cache *eval.Cache,
) map[string]any {
	resp := responseValue(body, status)

	out := map[string]any{config.BuiltinResponse: resp, fieldStatus: status}
	inner := cloneScope(inputs)
	delete(inner, config.BuiltinCredential)
	inner[config.BuiltinResponse] = resp
	for _, name := range sortedKeys(target.Output) {
		expr := target.Output[name]
		v, err := cache.Eval(string(expr), inner)
		if err != nil {
			continue
		}
		out[name] = v
	}
	return out
}
