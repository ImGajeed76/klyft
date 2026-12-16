package config

import "testing"

func TestPrivateSubmitOutputs(t *testing.T) {
	const flow = `
[[submit]]
[submit.send]
method="POST"
path="/create"
[submit.output]
issued="{{ response.key }}"
id="{{ response.id }}"
[submit.once]
"API key"="issued"
`
	for _, tc := range []struct{ name, src, want string }{
		{"only one-time", flow, ""},
		{"copy public", "copy=['ID']\n" + flow + "[meta]\nID='{{ id }}'", ""},
		{"unknown copy", "copy=['ID']\n" + flow, "copy names unknown result"},
		{"never saved", flow + "[meta]\nLeak='{{ issued }}'", `reads "issued", which is not in scope`},
		{"unknown output", flow + "Token='absent'", "unknown output"},
		{"duplicate source", flow + "Token='issued'", "already used"},
		{"read", "[[request]]\nuse='list'\n[request.once]\nKey='x'", "once requires a submit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := loadAndValidate(t, map[string]string{"klyft.toml": minimalGlobal, "klyfts/create.toml": tc.src})
			if tc.want == "" {
				wantNoErrors(t, d)
			} else {
				wantError(t, d, tc.want)
			}
		})
	}
}

func TestCredentialTypeRequiresPrompt(t *testing.T) {
	for _, source := range []string{"input=true\ntype='password'", "env='DEMO_NAME'\ntype='text'"} {
		files := map[string]string{"klyft.toml": minimalGlobal + "\n[[credential]]\nname='user'\nattach='header'\nheader='X-User'\n" + source}
		wantError(t, loadAndValidate(t, files), "type requires input = true and must be text or secret")
	}
}
