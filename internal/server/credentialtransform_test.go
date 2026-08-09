package server

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// echoHeaderUpstream hands one request header back in the body, which is how an
// upstream that rejects a token and quotes it in its error behaves.
func echoHeaderUpstream(t *testing.T, header string) *upstream {
	t.Helper()

	up := &upstream{}
	up.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		//nolint:errcheck // nothing consumes a failed write in a test handler
		w.Write([]byte(`{"data":{"auth":"` + r.Header.Get(header) + `"}}`))
	}))
	t.Cleanup(up.Close)
	return up
}

// echoed renders one header expression, sends it, and returns what the page
// shows once the upstream has handed it back. The whole round trip, because
// every step of it is where the value could have been caught.
func echoed(t *testing.T, header, expr string) string {
	t.Helper()

	up := echoHeaderUpstream(t, header)
	files := fixture()
	files["requests/echo.toml"] = "[send]\npath = \"/echo\"\n\n[send.header]\n" +
		header + " = \"" + expr + "\"\n\n[output]\nback = \"{{ response.data.auth }}\"\n"
	files["views/dash.toml"] = "title = \"Dash\"\n\n[[request]]\nuse = \"echo\"\n\n" +
		"[[widget]]\ntype = \"stat\"\nlabel = \"Echoed\"\nvalue = \"{{ back }}\"\n"

	return get(t, newServer(t, up, files), "/views/dash", unlocked()).Body.String()
}

// The docs sanction reading a credential in the four wire blocks, and expr
// ships toBase64. What that produces is the credential in another spelling, and
// an upstream that echoes it back walks it into an output, a widget and the
// page. Matching on the raw value cannot see it.
func TestACredentialAWireBlockEncodedIsStillScrubbed(t *testing.T) {
	body := echoed(t, "X-Auth", "{{ toBase64(credential.token) }}")

	// The control first: without it, a page that rendered nothing at all would
	// pass this test, which is how the first version of it passed.
	if !strings.Contains(body, "Echoed") {
		t.Fatal("the widget did not render, so this proves nothing")
	}
	if encoded := base64.StdEncoding.EncodeToString([]byte(suppliedToken)); strings.Contains(body, encoded) {
		t.Errorf("the page carries the credential a wire block encoded: %q", encoded)
	}
}

// The other half of the same rule, and the reason the first one is hard: an
// expression that only asks whether a credential is set renders text the
// credential contributed no bytes to. Scrubbing that makes klyft rewrite its
// own config's words wherever they appear.
func TestAWireBlockThatOnlyBranchesOnACredentialIsNotOne(t *testing.T) {
	if body := echoed(t, "X-Mode",
		"{{ credential.token != '' ? 'production' : 'sandbox' }}"); !strings.Contains(body, "production") {
		t.Error("klyft redacted a word the credential contributed no bytes to")
	}
}

// A length is not the bytes either. Kept separate because telling these apart
// means comparing against a credential of the same length, and a decoy of the
// wrong one would call this a leak.
func TestAWireBlockThatOnlyMeasuresACredentialIsNotOne(t *testing.T) {
	if body := echoed(t, "X-Len",
		"{{ len(credential.token) > 3 ? 'long' : 'short' }}"); !strings.Contains(body, "long") {
		t.Error("klyft redacted a word derived from the credential's length, not its bytes")
	}
}

// A branch on what the credential says is still a branch. This is the harder
// half: it renders differently from a decoy, which a comparison against the
// real value alone reads as carrying the secret. Comparing the two decoys to
// each other separates them, because a branch gives both the same answer.
func TestAWireBlockThatBranchesOnAContentTestIsNotOne(t *testing.T) {
	up := echoHeaderUpstream(t, "X-Env")
	files := fixture()
	files["requests/echo.toml"] = `
[send]
path = "/echo"

[send.header]
X-Env = "{{ credential.token startsWith 'sk-live' ? 'production' : 'development' }}"

[output]
back = "{{ 'deployed to production' }}"
`
	files["views/dash.toml"] = `
title = "Dash"

[[request]]
use = "echo"

[[widget]]
type = "stat"
label = "Where"
value = "{{ back }}"
`
	body := get(t, newServer(t, up, files), "/views/dash", &http.Cookie{
		Name: credentialCookiePrefix + "token", Value: "sk-live-abcdef",
	}).Body.String()

	if strings.Contains(body, "[redacted]") {
		t.Error("klyft blanked a word out of the API's own answer")
	}
}

// An expression that needs structure in the credential succeeds on the real
// value and fails on a decoy, because a run of one letter has no structure.
// Reading that silence as "carries nothing" walked a JWT payload onto the page,
// so a decoy that will not render counts as carrying the secret.
func TestACredentialTakenApartIsStillScrubbed(t *testing.T) {
	for _, tc := range []struct{ name, credential, expr, secret string }{
		{
			"a JWT payload", "aaa.PAYLOADSECRET.ccc",
			"{{ split(credential.token, '.')[1] }}", "PAYLOADSECRET",
		},
		{
			"half of a basic auth pair", "admin:hunter2secret",
			"{{ split(credential.token, ':')[1] }}", "hunter2secret",
		},
		{
			"a decoded blob", `{"key":"SUPERSECRETKEY"}`,
			"{{ fromJSON(credential.token).key }}", "SUPERSECRETKEY",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := echoHeaderUpstream(t, "X-Auth")
			files := fixture()
			files["requests/echo.toml"] = "[send]\npath = \"/echo\"\n\n[send.header]\nX-Auth = \"" +
				tc.expr + "\"\n\n[output]\nback = \"{{ response.data.auth }}\"\n"
			files["views/dash.toml"] = "title = \"Dash\"\n\n[[request]]\nuse = \"echo\"\n\n" +
				"[[widget]]\ntype = \"stat\"\nlabel = \"Echoed\"\nvalue = \"{{ back }}\"\n"

			body := get(t, newServer(t, up, files), "/views/dash", &http.Cookie{
				Name: credentialCookiePrefix + "token", Value: tc.credential,
			}).Body.String()

			if !strings.Contains(body, "Echoed") {
				t.Fatal("the widget did not render, so this proves nothing")
			}
			if strings.Contains(body, tc.secret) {
				t.Errorf("the page carries %q, taken out of the credential", tc.secret)
			}
		})
	}
}
