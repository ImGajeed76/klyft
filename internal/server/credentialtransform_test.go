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
