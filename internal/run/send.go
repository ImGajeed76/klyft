package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// The wire: sending one built request, deciding whether the answer counts as a
// success, and turning a response into something expressions can read.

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
		// url.Error prints the URL it was given, credentials and all, so the
		// cause is unwrapped out of it and the endpoint named from SafeURL.
		var wrapped *url.Error
		if errors.As(err, &wrapped) {
			err = wrapped.Err
		}
		if built.SafeURL == "" {
			return nil, 0, fmt.Errorf("%s request: %w", built.Method, err)
		}
		return nil, 0, fmt.Errorf("%s %s: %w", built.Method, built.SafeURL, err)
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

	return statusMessage(status, text)
}

// statusMessage is how a failure reads in the run panel. One place, so the
// config's own `error` and the fallback guess cannot format differently.
func statusMessage(status int, text string) string {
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
