package config

import (
	"slices"
	"testing"
)

func TestPollSecrets(t *testing.T) {
	const flow = `
[[step]]
[[step.element]]
type="secret"
name="token"
[[submit]]
[submit.send]
path="/start"
[submit.poll]
use="status"
pass=["token"]
until="{{ true }}"
`
	files := map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/status.toml": `
[input]
token={required=true}
alias={default="{{ token }}"}
[send]
path="/status"
[output]
echoed="{{ alias }}"
public="{{ response.state }}"
`,
	}
	for _, tc := range []struct{ name, trailer, want string }{
		{"derived", `
[submit.output]
result="{{ poll.echoed }}"
[meta]
Result="{{ result }}"
`, `meta "Result" reads "result", which carries a secret`},
		{"direct", `
[submit.meta]
Result="{{ poll['echoed'] }}"
`, `meta "Result" reads a value that carries a secret`},
		{"whole", `
[submit.meta]
Result="{{ poll.public }}: {{ poll }}"
`, `meta "Result" reads a value that carries a secret`},
		{"dynamic", `
[submit.meta]
Result="{{ poll.public }}: {{ poll[response.key] }}"
`, `meta "Result" reads a value that carries a secret`},
		{"poll error", `
error="Failed {{ poll.echoed }}"
`, "poll error reads a value that carries a secret element"},
		{"response error", `
[submit.response]
error="Failed {{ token }}"
`, "response error reads a value that carries a secret element"},
		{"public", `
error="{{ poll.public }}"
[submit.response]
error="{{ response.message }}"
[submit.output]
result="{{ poll.public }}"
[submit.meta]
Status="{{ poll.http_status }}"
[meta]
Result="{{ result }}"
`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files["klyfts/flow.toml"] = flow + tc.trailer
			d := loadAndValidate(t, files)
			if tc.want == "" {
				wantNoErrors(t, d)
			} else {
				wantError(t, d, tc.want)
			}
		})
	}
}

func TestViewSecretBoundaries(t *testing.T) {
	const view = `
[[element]]
type="secret"
name="token"
[[compute]]
copy="{{ token }}"
`
	const button = `
[[widget]]
type="button"
label="Open"
`
	files := map[string]string{
		"klyft.toml":          minimalGlobal,
		"requests/start.toml": "[input]\ntoken={}\n[send]\npath='/start'",
		"klyfts/flow.toml":    "[input]\ntoken={}\n[[submit]]\n[submit.send]\npath='/start'",
	}
	for _, tc := range []struct{ name, trailer, want string }{
		{"derived filter", `
[[element]]
type="text"
name="mirror"
default="{{ copy }}"
url=true
`, "secret in the URL"},
		{"request output", `
[[request]]
[request.send]
path="/call"
[request.output]
alias="{{ copy }}"
[[widget]]
type="link"
href="/details/{{ alias }}"
value="Details"
`, "secret in the URL"},
		{"option key", `
[[element]]
type="select"
name="project"
options=[{name="demo"}]
option_key="{{ token }}"
url=true
`, "secret in the URL"},
		{"action url", button + `request="start"
pass=["token"]`, "secret in the URL"},
		{"launch url", button + `klyft="flow"
input={token="{{ copy }}"}`, "secret in the URL"},
		{"inline meta", button + `[widget.send]
path="/start"
[widget.meta]
Result="{{ copy }}"`, `meta "Result" reads a value that carries a secret`},
		{"inline error", button + `[widget.send]
path="/start"
[widget.response]
error="{{ copy }}"`, "response error reads a value that carries a secret element"},
		{"row action", `
[[widget]]
type="table"
source="{{ [copy] }}"
[[widget.column]]
type="actions"
[[widget.column.action]]
label="Open"
request="start"
input={token="{{ row }}"}
`, "secret in the URL"},
		{"grouped inline meta", `
[[widget]]
type="table"
source="{{ [copy] }}"
[[widget.column]]
type="actions"
[[widget.column.action]]
label="Open"
[widget.column.action.send]
path="/start"
[widget.column.action.meta]
Result="{{ row }}"
`, `meta "Result" reads a value that carries a secret`},
		{"public", button + `request="start"
input={token="public"}
[[widget]]
type="button"
label="Run"
[widget.send]
path="/start"
[widget.send.body]
value="{{ copy }}"
[widget.meta]
Result="{{ response.state }}"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files["views/list.toml"] = view + tc.trailer
			d := loadAndValidate(t, files)
			if tc.want == "" {
				wantNoErrors(t, d)
			} else {
				wantError(t, d, tc.want)
			}
		})
	}
}

func TestDottedInputs(t *testing.T) {
	const request = `
[input]
target.required=true
next={default="{{ target }}"}
target.env="TARGET"
[input.other]
default="{{ next }}"
[send]
path="/start"
`
	r, _, err := DecodeRequest("start", "requests/start.toml", request)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.InputOrder, []string{"target", "next", "other"}) {
		t.Errorf("got order %v", r.InputOrder)
	}
	wantNoErrors(t, loadAndValidate(t, map[string]string{"klyft.toml": minimalGlobal, "requests/start.toml": request}))
}

func TestNestedLiteralData(t *testing.T) {
	files := map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/start.toml": `
[input]
opts={default={retries=3,items=[{name="demo"}]}}
[send]
path="/start"
[send.body]
config={cpu=1,items=[{name="demo"}]}
`,
		"klyfts/flow.toml": `
[[submit]]
[submit.send]
path="/start"
[submit.send.body]
items=[{name="demo"}]
[submit.poll]
until="{{ true }}"
[submit.poll.send]
path="/status"
[submit.poll.send.body]
details={recursive={a=[{name="demo"}]}}
`,
		"views/list.toml": `
[[widget]]
type="table"
source=["demo"]
[[widget.column]]
type="actions"
[[widget.column.action]]
label="Run"
[widget.column.action.send]
path="/start"
[widget.column.action.send.body]
records=[{name="demo"}]
`,
	}
	wantNoErrors(t, loadAndValidate(t, files))
	files["requests/start.toml"] += "\n[send.bodi]\nconfig={cpu=2}"
	wantError(t, loadAndValidate(t, files), "unknown key")
	files["views/wrong.toml"] = "send.body.item.name='invalid'"
	wantError(t, loadAndValidate(t, files), `unknown key "send.body.item.name"`)
}

func TestSidebarRequiresLaunchInputs(t *testing.T) {
	files := map[string]string{"klyft.toml": minimalGlobal + "\n[[sidebar]]\nname='Open'\nklyft='flow'"}
	for _, tc := range []struct {
		extra string
		valid bool
	}{
		{"", false},
		{",default=''", false},
		{`,default="{{ '' }}"`, false},
		{`,default="{{ nil }}"`, false},
		{`,default="{{ false }}"`, true},
		{`,default="{{ 0 }}"`, true},
		{`,default="{{ 'demo' }}"`, true},
		{`,default="{{ now() }}"`, true},
		{",default='demo'", true},
		{",default=0", true},
		{",default=false", true},
		{",env='EXAMPLE_SOURCE'", true},
		{",env='EXAMPLE_SOURCE',default=''", true},
		{`,env='EXAMPLE_SOURCE',default="{{ '' }}"`, true},
		{`,env='EXAMPLE_SOURCE',default="{{ nil }}"`, true},
	} {
		files["klyfts/flow.toml"] = "[input]\nsource={required=true" + tc.extra + "}\n[[submit]]\n[submit.send]\npath='/start'"
		d := loadAndValidate(t, files)
		if tc.valid {
			wantNoErrors(t, d)
		} else {
			wantError(t, d, `sidebar entry 1 does not supply required input "source"`)
		}
	}
}

func TestButtonInputsOmitEmptyValues(t *testing.T) {
	const table = "[[widget]]\ntype='table'\nsource=[{id='a'}]\n[[widget.column]]\n"
	for _, button := range []struct{ name, start string }{
		{"widget", "[[widget]]\ntype='button'\n"},
		{"column", table + "type='button'\n"},
		{"grouped", table + "type='actions'\n[[widget.column.action]]\n"},
	} {
		for _, target := range []string{"request", "klyft"} {
			t.Run(button.name+"/"+target, func(t *testing.T) {
				for _, tc := range []struct {
					name, fallback, wire string
					valid                bool
				}{
					{"empty", "", "", false},
					{"empty expression", "", "{{ '' }}", false},
					{"nil literal", "", "{{ nil }}", false},
					{"empty literals", "", "{{ nil }}{{ '' }}", false},
					{"nil with text", "", "item-{{ nil }}", true},
					{"nil fallback", `,default="{{ nil }}"`, "", false},
					{"nil with default", ",default='demo'", "{{ nil }}", true},
					{"nil with environment", ",env='EXAMPLE_SOURCE'", "{{ nil }}", true},
					{"false", "", "{{ false }}", true},
					{"zero", "", "{{ 0 }}", true},
					{"empty fallback", `,default="{{ '' }}"`, "", false},
					{"default", ",default='demo'", "{{ '' }}", true},
					{"environment", ",env='EXAMPLE_SOURCE'", "", true},
					{"computed", "", "{{ now() }}", true},
					{"nonempty", "", "{{ 'demo' }}", true},
				} {
					t.Run(tc.name, func(t *testing.T) {
						input := "[input]\nsource={required=true" + tc.fallback + "}\n"
						d := loadAndValidate(t, map[string]string{
							"klyft.toml":        minimalGlobal,
							"requests/run.toml": input + "[send]\npath='/run'",
							"klyfts/run.toml":   input + "[[submit]]\n[submit.send]\npath='/run'",
							"views/demo.toml":   button.start + "label='Go'\n" + target + "='run'\ninput={source=\"" + tc.wire + "\"}",
						})
						if tc.valid {
							wantNoErrors(t, d)
						} else {
							wantError(t, d, `does not supply required input "source"`)
						}
					})
				}
			})
		}
	}
}

func TestDirectSubmitWiringKeepsEmptyValues(t *testing.T) {
	for _, wire := range []string{"", "{{ '' }}", "{{ nil }}"} {
		wantNoErrors(t, loadAndValidate(t, map[string]string{
			"klyft.toml":        minimalGlobal,
			"requests/run.toml": "[input]\nsource={required=true}\n[send]\npath='/run'",
			"klyfts/run.toml":   "[[submit]]\nuse='run'\ninput={source=\"" + wire + "\"}",
		}))
	}
}

func TestDottedComputeOrder(t *testing.T) {
	files := map[string]string{
		"klyft.toml": minimalGlobal,
		"views/list.toml": `
[[compute]]
settings.limit=3
previous="{{ settings.limit }}"
settings.nested.size=10
[[widget]]
type="stat"
value="{{ previous }}"
[[compute]]
settings={limit=4,nested={size=12}}
latest="{{ settings.nested.size }}"
`,
	}
	cfg, d, err := LoadAndValidate(writeConfig(t, files))
	if err != nil {
		t.Fatal(err)
	}
	wantNoErrors(t, d)
	want := []BlockRef{
		{Kind: BlockCompute, Name: "settings"},
		{Kind: BlockCompute, Name: "previous"},
		{Kind: BlockWidget},
		{Kind: BlockCompute, Index: 1, Name: "settings"},
		{Kind: BlockCompute, Index: 1, Name: "latest"},
	}
	if got := cfg.View["list"].Blocks; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDisabledBelongsToIndividualActions(t *testing.T) {
	const header = `
[[widget]]
type="table"
source=[{id="one"}]
[[widget.column]]
type="actions"
`
	const item = `
[[widget.column.action]]
label="Start"
`
	const send = `
[widget.column.action.send]
path="/start/{{ row.id }}"
`
	const disabled = "disabled='{{ row.id == \"one\" }}'\n"
	files := map[string]string{"klyft.toml": minimalGlobal, "views/demo.toml": header + disabled + item + send}
	wantError(t, loadAndValidate(t, files), "put disabled on each action")
	files["views/demo.toml"] = header + item + disabled + send
	wantNoErrors(t, loadAndValidate(t, files))
}

func TestProseDestinationsFollowLinkRules(t *testing.T) {
	const start = `
[[element]]
type="secret"
name="token"
[[compute]]
derived="{{ token }}"
`
	for _, text := range []string{
		`[[widget]]
type = "text"
value = "[Read](https://example.org/{{ derived }})"`,
		`[[element]]
type = "text"
name = "field"
help = "[Read]({{ derived }})"`,
		`[[widget]]
type = "button"
label = "Act"
confirm = "[Read]({{ token }})"
[widget.send]
path="/action"`,
	} {
		d := loadAndValidate(t, map[string]string{"klyft.toml": minimalGlobal, "views/list.toml": start + text})
		wantError(t, d, "inline link cannot put a secret in the URL")
	}
}

func TestLiteralActionLabels(t *testing.T) {
	files := map[string]string{
		"klyft.toml": minimalGlobal,
		"klyfts/demo.toml": `
[button]
label="Deploy {{ missing }}"
[[submit]]
[submit.send]
path="/deploy"
`,
		"views/list.toml": `
[[widget]]
type="table"
source=[{service="worker"}]
[[widget.column]]
type="actions"
[[widget.column.action]]
label="Deploy {{ row.service }}"
[widget.column.action.send]
path="/deploy/{{ row.service }}"
`,
	}
	d := loadAndValidate(t, files)
	wantError(t, d, "button label contains an expression")
	wantError(t, d, "action 1 label contains an expression")
}
