package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// A `secret` element is masked on the review screen, and its value still
// reached the run JSON, which the browser keeps in local storage. A load check
// caught one route to that and missed four, because it followed a form's own
// outputs and the value also travels through a request's inputs, a second form,
// and a submit's wiring.
//
// Scrubbed by value at run time instead. Every one of those routes ends at the
// same executor, so one seam covers them without knowing the shape of the graph.
func TestASecretElementNeverReachesTheRunRecord(t *testing.T) {
	const secret = "S3CRET-PASTED-BY-A-PERSON"

	base := func() map[string]string {
		files := fixture()
		files["klyft.toml"] = strings.Replace(files["klyft.toml"],
			"name = \"Dash\"\nview = \"dash\"", "name = \"K\"\nklyft = \"k\"", 1)
		files["requests/r.toml"] = `
[input]
tok = {}

[send]
method = "POST"
path = "/x"

[meta]
title = "Ran"
Token = "{{ tok }}"
`
		return files
	}

	cases := []struct{ name, form, klyft string }{
		{
			// The route a load check on a klyft's own meta does not see: the
			// value is wired into a request, and the request's meta prints it.
			name: "through a submit into a request's meta",
			form: `
[[element]]
name = "api_key"
type = "secret"
label = "Key"

[output]
api_key = "{{ api_key }}"
`,
			klyft: `
[[step]]
title = "Key"
form = "f"

[[submit]]
use = "r"

  [submit.input]
  tok = "{{ api_key }}"

[meta]
title = "Done"
`,
		},
		{
			// Renamed on the way out of the form, so the klyft never sees the
			// element's own name.
			name: "renamed by the form's output",
			form: `
[[element]]
name = "api_key"
type = "secret"
label = "Key"

[output]
carried = "{{ api_key }}"
`,
			klyft: `
[[step]]
title = "Key"
form = "f"

[[submit]]
use = "r"

  [submit.input]
  tok = "{{ carried }}"

[meta]
title = "Done"
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := base()
			files["forms/f.toml"] = tc.form
			files["klyfts/k.toml"] = tc.klyft

			s := newServer(t, newUpstream(t), files)
			w := post(t, s, "/klyfts/k/submit",
				map[string][]string{"s0_api_key": {secret}}, unlocked())

			var started struct {
				ID string `json:"id"`
			}
			trigger := w.Header().Get("HX-Trigger")
			if trigger == "" {
				t.Fatalf("no run started: %d %.200q", w.Code, w.Body.String())
			}
			var payload struct {
				Started struct {
					ID string `json:"id"`
				} `json:"klyft:run-started"`
			}
			if err := json.Unmarshal([]byte(trigger), &payload); err != nil {
				t.Fatalf("unreadable trigger %q: %v", trigger, err)
			}
			started.ID = payload.Started.ID
			awaitRun(t, s, started.ID)

			body := get(t, s, "/runs/"+started.ID, unlocked()).Body.String()

			// The control: the meta pair has to be there at all, or a run that
			// recorded nothing would pass this.
			if !strings.Contains(body, "Token") {
				t.Fatalf("the run recorded no Token pair, so this proves nothing: %s", body)
			}
			if strings.Contains(body, secret) {
				t.Errorf("the run JSON carries the pasted secret: %s", body)
			}
		})
	}
}
