package run

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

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

// wrappedValues renders every credential's `value` once, so the scrub knows the
// bytes that will actually go on the wire.
//
// Exact rather than a guess: a credential's value is scope-checked against
// `credential` alone, so nothing else can change what it renders to, and
// rendering it here gives the same string the request will.
func wrappedValues(
	global *config.Global, cache *eval.Cache, credentials map[string]string,
) []string {
	if global == nil {
		return nil
	}

	scope := eval.Scope{config.BuiltinCredential: credentials}
	out := make([]string, 0, len(global.Credential))
	for i := range global.Credential {
		c := &global.Credential[i]
		if c.Value.IsZero() {
			continue
		}
		if rendered, err := cache.EvalString(string(c.Value), scope); err == nil {
			out = append(out, rendered)
		}
	}
	return out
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
