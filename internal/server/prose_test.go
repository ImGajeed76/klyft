package server

import (
	"net/url"
	"strings"
	"testing"
)

func TestAuthoredProse(t *testing.T) {
	files := fixture()
	files["views/prose.toml"] = `
[[compute]]
name = "**literal** [click](https://untrusted.example/) <x>"
destination = "https://example.org/x?a=1&b=2"
[[widget]]
type="text"
value="**{{ name }}** and *more* [View project]({{ destination }})"
[[widget]]
type="button"
label="Open"
klyft="flow"
confirm="Check **{{ name }}** [Help](https://example.org/help)"
[[widget]]
type="text"
empty="*No news*"
value=""
[[widget]]
type="link"
value="Details"
href="https://example.org/widget"
`
	s := newServer(t, newUpstream(t), files)
	body := get(t, s, "/views/prose", unlocked()).Body.String()
	for _, want := range []string{
		"<strong>**literal** [click](https://untrusted.example/) &lt;x&gt;</strong>", "<em>more</em>", "<em>No news</em>",
		`https://example.org/x?a=1&amp;b=2`, ">View project</a>", ">Help</a>", `id="external-link"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(body, "<x>") || strings.Contains(body, `href="https://untrusted.example`) {
		t.Fatal("data became markup")
	}
}

func TestFormattedValidationAndConfirmation(t *testing.T) {
	files := fixture()
	files["forms/pick.toml"] = `
export=["target"]
[[element]]
name="target"
type="text"
label="Target"
required=true
help="Pick a **target**"
[element.messages]
required="*Required*"
`
	files["klyfts/flow.toml"] = `
[review]
Choice="Pick **{{ target }}**"
[[step]]
form="pick"
[button]
confirm="Apply to **{{ target }}**?"
[[submit]]
use="write"
pass=["target"]
`
	s := newServer(t, newUpstream(t), files)
	const path = "/klyfts/flow"
	errBody := post(t, s, path, url.Values{"_step": {"0", "1"}}, unlocked()).Body.String()
	if !strings.Contains(errBody, "Pick a <strong>target</strong>") || !strings.Contains(errBody, "<em>Required</em>") {
		t.Fatal("missing formatted help or error")
	}
	body := post(t, s, path, url.Values{"_step": {"0", "1"}, "s0_target": {"**abc**"}}, unlocked()).Body.String()
	for _, want := range []string{"Pick <strong>**abc**</strong>", "Apply to <strong>**abc**</strong>?", `commandfor="confirm-submit"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}
