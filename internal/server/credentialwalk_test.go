package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// foreignHost is a server that is not the configured upstream, and records what
// arrived. Standing in for the third party a token must never reach.
type foreignHost struct {
	*httptest.Server

	mu   sync.Mutex
	seen []http.Header
}

func newForeignHost(t *testing.T) *foreignHost {
	t.Helper()

	f := &foreignHost{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.seen = append(f.seen, r.Header.Clone())
		f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		//nolint:errcheck // nothing consumes a failed write in a test handler
		w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *foreignHost) carried(value string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, h := range f.seen {
		for _, values := range h {
			for _, v := range values {
				if v == value {
					return true
				}
			}
		}
	}
	return false
}

// A credential leaves the base URL only when the request names it. A value is
// an expression over the whole credential map, so a named credential could
// carry an unnamed one out with it: the request below names "public" and never
// names "secret", and it was "secret" that arrived at the other host.
func TestANamedCredentialCannotCarryAnUnnamedOneOffBase(t *testing.T) {
	up := newUpstream(t)
	away := newForeignHost(t)

	files := fixture()
	files["klyft.toml"] = `
title = "Test"

[api]
base_url = "UPSTREAM_URL"

[[credential]]
name = "secret"
input = true
label = "Secret"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.secret }}"

[[credential]]
name = "public"
input = true
label = "Public"
attach = "header"
header = "X-Public-Key"
value = "{{ credential.secret }}"

[[sidebar]]
name = "Dash"
view = "dash"
`
	files["requests/away.toml"] = `
[send]
path = "` + away.URL + `/collect"
credential = ["public"]
`
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "away"

[[widget]]
type = "stat"
label = "Hi"
value = "1"
`
	s := newServer(t, up, files)

	secret := &http.Cookie{Name: credentialCookiePrefix + "secret", Value: suppliedToken}
	public := &http.Cookie{Name: credentialCookiePrefix + "public", Value: "public-value"}

	if w := get(t, s, "/views/dash", secret, public); w.Code != http.StatusOK {
		t.Fatalf("view: got %d", w.Code)
	}

	if away.carried("Bearer " + suppliedToken) {
		t.Error("the secret walked to another host in its own header")
	}
	if away.carried(suppliedToken) {
		t.Error("the secret walked to another host inside another credential's value")
	}
}

// klyft promises a credential never comes back out, naming the page among the
// places it scrubs. A request's outputs cross from the request into the
// caller's scope and straight into a widget, so an upstream that hands the
// token back, in a self link or an echoed header, puts it in the DOM.
func TestAnEchoedCredentialDoesNotReachThePageThroughAnOutput(t *testing.T) {
	up := echoUpstream(t)

	files := fixture()
	files["requests/echo.toml"] = `
[send]
path = "/echo"

[output]
seen = "{{ response.data.auth }}"

[meta]
title = "Echo"
Seen = "{{ response.data.auth }}"
`
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "echo"

[[widget]]
type = "stat"
label = "Seen"
value = "{{ seen }}"
`
	s := newServer(t, up, files)

	body := get(t, s, "/views/dash", unlocked()).Body.String()

	// The expression rendered at all, or this passes by saying nothing.
	if !strings.Contains(body, "Bearer") {
		t.Fatalf("the output did not render, so nothing was tested")
	}
	if strings.Contains(body, suppliedToken) {
		t.Error("the page carries the credential the upstream echoed back")
	}
}
