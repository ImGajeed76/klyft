package run

import (
	"fmt"
	"maps"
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

	// Off the base URL, a value may read only the credentials this request
	// named. A value is an expression over the whole credential map, so one
	// named credential could otherwise render an unnamed one into its own
	// header and carry it out, which is the rule this whole function is.
	valueScope := scope
	if explicit && !relative {
		valueScope = scopeWithCredentials(scope, b.credentials, wanted)
	}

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

		// Nothing of its own to send. Without this a credential klyft holds no
		// value for still attaches, because its wrapper renders to the scheme
		// word alone, or to whatever else it can reach.
		if b.credentials[c.Name] == "" {
			continue
		}

		value, err := b.credentialValue(c, valueScope)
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

// scopeWithCredentials copies scope with the credential map narrowed to names.
func scopeWithCredentials(
	scope eval.Scope, held map[string]string, names []string,
) eval.Scope {
	narrowed := make(map[string]string, len(names))
	for _, name := range names {
		if v, ok := held[name]; ok {
			narrowed[name] = v
		}
	}

	out := make(eval.Scope, len(scope))
	maps.Copy(out, scope)
	out[config.BuiltinCredential] = narrowed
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
