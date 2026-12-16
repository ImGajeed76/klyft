package run

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

var errNoResponse = errors.New("no response")

// Classify while we still have the wrapped error. Its text may include the
// request URL, so never pass that text through to the logger.
func sendCause(err error) string {
	var network net.Error
	if errors.Is(err, errNoResponse) || (errors.As(err, &network) && network.Timeout()) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns"
	}
	var certificate *tls.CertificateVerificationError
	var header tls.RecordHeaderError
	if errors.As(err, &certificate) || errors.As(err, &header) || errors.Is(err, http.ErrSchemeMismatch) {
		return "tls"
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return "unreachable"
	}
	return "transport"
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
			return nil, 0, fmt.Errorf("%w within %s", errNoResponse, timeout)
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

// putResponse puts a finished response into a scope.
//
// Every place that does this goes through here, so the runtime cannot drift
// from config.ResponseBuiltins, which is the list the load-time scope check
// answers from. A name supplied at run time and not permitted at load, or the
// reverse, is a config that verifies clean and fails in the browser.
func putResponse(scope map[string]any, body []byte, status int) {
	scope[config.BuiltinResponse] = responseValue(body)
	scope[config.BuiltinStatus] = status
}

// responseValue turns a response body into something expressions can read.
//
// The body and nothing else; the status sits beside it as `http_status`. See
// config.BuiltinStatus.
//
// A body that is not JSON is exposed as text rather than being an error, since
// plenty of APIs answer errors in HTML and a config should be able to say so.
func responseValue(body []byte) any {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var decoded any
	// Decode accepts a stream. A response must be one complete JSON value.
	if decoder.Decode(&decoded) != nil || len(bytes.Trim(body[decoder.InputOffset():], " \t\r\n")) != 0 {
		return string(body)
	}
	value, err := responseNumbers(decoded)
	if err != nil {
		return string(body)
	}
	return value
}

// Keep ordinary JSON numbers as floats for Expr. Past the safe integer range
// a float can alias adjacent IDs, so recover the integer from its original token.
func responseNumbers(value any) (any, error) {
	switch v := value.(type) {
	case json.Number:
		f, err := v.Float64()
		if err != nil || (f > -1<<53 && f < 1<<53) {
			return f, err
		}
		if n, err := v.Int64(); err == nil {
			return n, nil
		}
		if n, err := strconv.ParseUint(v.String(), 10, 64); err == nil {
			return n, nil
		}
		return f, nil
	case []any:
		for i, item := range v {
			n, err := responseNumbers(item)
			if err != nil {
				return nil, err
			}
			v[i] = n
		}
	case map[string]any:
		for key, item := range v {
			n, err := responseNumbers(item)
			if err != nil {
				return nil, err
			}
			v[key] = n
		}
	}
	return value, nil
}

// statusMessage is how a failure reads in the run panel. One place, so the
// config's own `error` and the whole body it falls back to cannot format
// differently.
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
