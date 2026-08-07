// Package run builds and executes the HTTP requests a klyft config describes.
//
// Building is separated from executing on purpose. Turning a request file plus
// a set of values into an http.Request is a pure function with no network and no
// clock, which is the single highest-value thing to test in klyft: a wrong body
// does not crash, it quietly creates the wrong thing upstream.
package run

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// Attaching a credential to a built request: which ones go, what is actually
// sent, and where it is put.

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
