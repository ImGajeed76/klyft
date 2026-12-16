package config

import "testing"

// A secret element is masked on the review screen, which is the whole of what
// the type means. Meta is the channel that undoes it: rendered into the run
// JSON, kept in the browser's storage past Forget, and printed in full on the
// result screen. [meta] refuses a credential for exactly this, and klyft knows
// about only one other kind of secret by name.
func TestAKlyftsMetaMayNotNameASecretElement(t *testing.T) {
	files := func(meta string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[sidebar]]
name = "K"
klyft = "k"
`,
			"forms/f.toml": `
[[element]]
name = "api_key"
type = "secret"
label = "API key"

[[element]]
name = "note"
type = "text"
label = "Note"

[output]
api_key = "{{ api_key }}"
note = "{{ note }}"
`,
			"requests/r.toml": "[send]\nmethod = \"POST\"\npath = \"/x\"\n",
			"klyfts/k.toml": `
[[step]]
title = "Key"
form = "f"

[[submit]]
use = "r"

[meta]
` + meta,
		}
	}

	wantError(t, loadAndValidate(t, files(`title = "Ran"
Token = "{{ api_key }}"
`)), "carries a secret element")

	// The title is checked against what the steps collected, so it is the same
	// channel and has to be refused the same way.
	wantError(t, loadAndValidate(t, files(`title = "Ran with {{ api_key }}"
`)), "carries a secret element")

	// An ordinary element is what meta is for.
	wantNoErrors(t, loadAndValidate(t, files(`title = "Ran"
Note = "{{ note }}"
`)))
}

// The taint follows the output that carries the value, not the element's own
// name, because the klyft only ever sees what the form handed back.
func TestOnlyTheOutputThatCarriesASecretIsRefused(t *testing.T) {
	files := func(output, meta string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[sidebar]]
name = "K"
klyft = "k"
`,
			"forms/f.toml": `
[[element]]
name = "api_key"
type = "secret"
label = "API key"

[output]
` + output,
			"requests/r.toml": "[send]\nmethod = \"POST\"\npath = \"/x\"\n",
			"klyfts/k.toml": `
[[step]]
title = "Key"
form = "f"

[[submit]]
use = "r"

[meta]
` + meta,
		}
	}

	// Renamed on the way out, and still the same value.
	wantError(t, loadAndValidate(t, files(
		"passed_along = \"{{ api_key }}\"\n",
		"title = \"Ran\"\nT = \"{{ passed_along }}\"\n")),
		"carries a secret element")

	// Derived from it rather than repeating it, which klyft cannot tell apart
	// from carrying it and does not try to.
	wantError(t, loadAndValidate(t, files(
		"masked = \"{{ len(api_key) }}\"\n",
		"title = \"Ran\"\nT = \"{{ masked }}\"\n")),
		"carries a secret element")

	// An output that never reads the secret is ordinary.
	wantNoErrors(t, loadAndValidate(t, files(
		"fixed = \"{{ 'always this' }}\"\n",
		"title = \"Ran\"\nT = \"{{ fixed }}\"\n")))
}

func TestStandaloneFailureMessagesRespectSecretWiring(t *testing.T) {
	files := map[string]string{
		"klyft.toml": minimalGlobal,
		"klyfts/flow.toml": `
[[step]]
[[step.element]]
type="secret"
name="token"
[[submit]]
use="start"
input.key="{{ token }}"
`,
		"requests/start.toml": `
[input]
key={required=true}
alias={default="{{ key }}"}
[send]
path="/start"
[response]
error="{{ alias }}"
[poll]
until="{{ true }}"
error="{{ key }}"
[poll.send]
path="/status"
`,
	}
	d := loadAndValidate(t, files)
	wantError(t, d, "response error reads a value that carries a secret element")
	wantError(t, d, "poll error reads a value that carries a secret element")
	files["klyfts/flow.toml"] = "[[submit]]\nuse='start'\ninput.key='public'"
	wantNoErrors(t, loadAndValidate(t, files))
}
