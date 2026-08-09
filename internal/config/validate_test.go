package config

import (
	"maps"
	"strings"
	"testing"
)

// loadAndValidate is the whole pipeline, which is how these checks are actually
// reached in the CLI.
func loadAndValidate(t *testing.T, files map[string]string) Diagnostics {
	t.Helper()

	root := writeConfig(t, files)
	cfg, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return append(diags, Validate(cfg)...)
}

// wantError asserts that some diagnostic mentions want, and prints everything
// collected when it does not, since a near-miss is the usual failure.
func wantError(t *testing.T, ds Diagnostics, want string) {
	t.Helper()
	for _, d := range ds {
		if d.Severity == SeverityError && strings.Contains(d.Summary, want) {
			return
		}
	}
	t.Fatalf("no error mentioning %q. Got:\n%s", want, ds.Error())
}

// hasError reports whether one was raised, for a table where some rows are
// meant to pass.
func hasError(ds Diagnostics, want string) bool {
	for _, d := range ds {
		if d.Severity == SeverityError && strings.Contains(d.Summary, want) {
			return true
		}
	}
	return false
}

func wantNoWarning(t *testing.T, ds Diagnostics, unwanted string) {
	t.Helper()
	for _, d := range ds {
		if d.Severity == SeverityWarning && strings.Contains(d.Summary, unwanted) {
			t.Fatalf("unwanted warning %q", d.Summary)
		}
	}
}

func wantWarning(t *testing.T, ds Diagnostics, want string) {
	t.Helper()
	for _, d := range ds {
		if d.Severity == SeverityWarning && strings.Contains(d.Summary, want) {
			return
		}
	}
	t.Fatalf("no warning mentioning %q. Got:\n%s", want, ds.Error())
}

func wantNoErrors(t *testing.T, ds Diagnostics) {
	t.Helper()
	if ds.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", ds.Error())
	}
}

// TestScopeCatchesUnwiredValue is the property the whole design was arranged
// around: a value that is not available yet is caught before anything runs.
func TestScopeCatchesUnwiredValue(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/clone.toml": `
[input]
version = { required = true }

[send]
method = "POST"
path = "/clone"

[send.body]
newid = "{{ version }}"
`,
		"forms/basics.toml": `
[[element]]
name = "name"
type = "text"
label = "Name"

[output]
name = "{{ name }}"
`,
		"klyfts/create.toml": `
title = "Create"

[[step]]
title = "Basics"
form = "basics"

[[submit]]
use = "clone"

  [submit.input]
  version = "{{ version }}"
`,
	})

	wantError(t, ds, `reads "version", which is not in scope here`)

	// The diagnostic has to say what IS available, or it only tells you that
	// you are wrong and not how to be right.
	var sawScope bool
	for _, d := range ds {
		if strings.Contains(d.Detail, "in scope here") && strings.Contains(d.Detail, "name") {
			sawScope = true
		}
	}
	if !sawScope {
		t.Error("the diagnostic should list what is in scope")
	}
}

// TestScopeThreadsThroughBlocks checks that a request's outputs become readable
// below it and not above it, which is the top-to-bottom rule in action.
func TestScopeThreadsThroughBlocks(t *testing.T) {
	base := map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/list-projects.toml": `
[send]
path = "/projects"

[output]
projects = "{{ response.data }}"
`,
	}

	t.Run("reading below the request is fine", func(t *testing.T) {
		files := filesWith(base, map[string]string{
			"forms/f.toml": `
[[request]]
use = "list-projects"

[[element]]
name = "project"
type = "select"
label = "Project"
options = "{{ projects }}"
`,
		})
		wantNoErrors(t, loadAndValidate(t, files))
	})

	t.Run("reading above the request is not", func(t *testing.T) {
		files := filesWith(base, map[string]string{
			"forms/f.toml": `
[[element]]
name = "project"
type = "select"
label = "Project"
options = "{{ projects }}"

[[request]]
use = "list-projects"
`,
		})
		wantError(t, loadAndValidate(t, files), `reads "projects", which is not in scope here`)
	})
}

func TestCrossReferences(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "step names a form that does not exist",
			files: map[string]string{
				"klyft.toml":        minimalGlobal,
				"klyfts/k.toml":     "title = \"K\"\n\n[[step]]\ntitle = \"S\"\nform = \"nope\"\n",
				"forms/basics.toml": "[[element]]\nname = \"a\"\ntype = \"text\"\n",
			},
			want: `uses form "nope", which does not exist`,
		},
		{
			name: "submit names a request that does not exist",
			files: map[string]string{
				"klyft.toml":    minimalGlobal,
				"klyfts/k.toml": "title = \"K\"\n\n[[submit]]\nuse = \"nope\"\n",
			},
			want: `uses request "nope", which does not exist`,
		},
		{
			name: "sidebar points at a missing view",
			files: map[string]string{
				"klyft.toml": minimalGlobal + "\n[[sidebar]]\nname = \"X\"\nview = \"nope\"\n",
			},
			want: `points at view "nope", which does not exist`,
		},
		{
			name: "poll uses a request that does not exist",
			files: map[string]string{
				"klyft.toml": minimalGlobal,
				"requests/r.toml": `
[send]
method = "POST"
path = "/x"

[send.poll]
use = "nope"
until = "{{ poll.done }}"
`,
			},
			want: `poll uses request "nope", which does not exist`,
		},
		{
			name: "poll polls itself",
			files: map[string]string{
				"klyft.toml": minimalGlobal,
				"requests/r.toml": `
[send]
method = "POST"
path = "/x"

[send.poll]
use = "r"
until = "{{ poll.done }}"
`,
			},
			want: "would never terminate",
		},
		{
			name: "async request with no until condition",
			files: map[string]string{
				"klyft.toml":      minimalGlobal,
				"requests/s.toml": "[send]\npath = \"/s\"\n",
				"requests/r.toml": `
[send]
method = "POST"
path = "/x"

[send.poll]
use = "s"
`,
			},
			want: "no until condition",
		},
		{
			name: "call site supplies an input the request never declared",
			files: map[string]string{
				"klyft.toml":      minimalGlobal,
				"requests/r.toml": "[send]\npath = \"/x\"\n",
				"forms/f.toml": `
[[request]]
use = "r"

  [request.input]
  surprise = "1"
`,
			},
			want: `supplies "surprise", which is not one of its inputs`,
		},
		{
			name: "call site omits a required input",
			files: map[string]string{
				"klyft.toml": minimalGlobal,
				"requests/r.toml": `
[input]
project = { required = true }

[send]
path = "/x/{{ project }}"
`,
				"forms/f.toml": "[[request]]\nuse = \"r\"\n",
			},
			want: `does not supply required input "project"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, loadAndValidate(t, tt.files), tt.want)
		})
	}
}

// TestRequiredInputSatisfiedByDefault checks that a default, a fixed value, or
// an env var each satisfy a requirement without the caller saying anything.
func TestRequiredInputSatisfiedByDefault(t *testing.T) {
	for _, satisfier := range []string{
		`project = { required = true, default = "atlas" }`,
		`project = { required = true, value = "atlas" }`,
		`project = { required = true, env = "KLYFT_PROJECT" }`,
	} {
		t.Run(satisfier, func(t *testing.T) {
			wantNoErrors(t, loadAndValidate(t, map[string]string{
				"klyft.toml":      minimalGlobal,
				"requests/r.toml": "[input]\n" + satisfier + "\n\n[send]\npath = \"/x/{{ project }}\"\n",
				"forms/f.toml":    "[[request]]\nuse = \"r\"\n",
			}))
		})
	}
}

func TestWidgetSpanOutOfRange(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"views/v.toml": `
title = "V"

[[widget]]
type = "stat"
span = 20
value = "1"
`,
	})
	wantError(t, ds, "has span 20")
}

// An omitted span is the full width, not an error: a widget that says nothing
// about its size should render, and a whole row is the readable outcome.
func TestWidgetWithoutSpanIsFine(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"views/v.toml": `
title = "V"

[[widget]]
type = "stat"
value = "1"
`,
	})
	if ds.HasErrors() {
		t.Fatalf("a widget without a span must be valid:\n%s", ds.Error())
	}
}

// TestMutatingRequestInViewWarns checks the advisory. It must not be an error:
// the config author is trusted, and this is legal but usually a mistake.
func TestMutatingRequestInViewWarns(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml":      minimalGlobal,
		"requests/d.toml": "[send]\nmethod = \"DELETE\"\npath = \"/x\"\n",
		"views/v.toml":    "title = \"V\"\n\n[[request]]\nuse = \"d\"\n",
	})

	if ds.HasErrors() {
		t.Fatalf("this should warn, not fail:\n%s", ds.Error())
	}
	if _, warns := ds.Counts(); warns == 0 {
		t.Fatalf("expected a warning, got:\n%s", ds.Error())
	}
}

func TestValidateRuleConstraintsAfterFirst(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"forms/f.toml": `
[[element]]
name = "cores"
type = "number"
label = "Cores"

  [[element.validate]]
  required = true
  message = "needed"

  [[element.validate]]
  max = 8
  message = "too many"
`,
	})
	wantError(t, ds, "validate rule 2 sets max")
}

func TestElementChecks(t *testing.T) {
	tests := []struct {
		name    string
		element string
		want    string
	}{
		{
			name:    "unknown type",
			element: "[[element]]\nname = \"a\"\ntype = \"slider\"\n",
			want:    `unknown type "slider"`,
		},
		{
			name:    "select without options",
			element: "[[element]]\nname = \"a\"\ntype = \"select\"\n",
			want:    "needs options",
		},
		{
			name:    "value-collecting element with no name",
			element: "[[element]]\ntype = \"text\"\nlabel = \"x\"\n",
			want:    "has no name",
		},
		{
			name: "duplicate element names",
			element: "[[element]]\nname = \"a\"\ntype = \"text\"\n\n" +
				"[[element]]\nname = \"a\"\ntype = \"text\"\n",
			want: `duplicate element name "a"`,
		},
		{
			name: "option_label without option_value",
			element: "[[element]]\nname = \"a\"\ntype = \"select\"\n" +
				"options = \"{{ [1,2] }}\"\noption_label = \"name\"\n",
			want: "sets option_label without option_value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, loadAndValidate(t, map[string]string{
				"klyft.toml":   minimalGlobal,
				"forms/f.toml": tt.element,
			}), tt.want)
		})
	}
}

func TestCredentialChecks(t *testing.T) {
	tests := []struct {
		name       string
		credential string
		want       string
	}{
		{
			name:       "no source",
			credential: "[[credential]]\nname = \"t\"\nattach = \"header\"\nheader = \"X\"\n",
			want:       "has no source",
		},
		{
			name:       "no attach",
			credential: "[[credential]]\nname = \"t\"\ninput = true\n",
			want:       "does not say where to attach",
		},
		{
			name:       "header attach without a header name",
			credential: "[[credential]]\nname = \"t\"\ninput = true\nattach = \"header\"\n",
			want:       "attaches to a header but names none",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, loadAndValidate(t, map[string]string{
				"klyft.toml": minimalGlobal + "\n" + tt.credential,
			}), tt.want)
		})
	}
}

// filesWith is base plus extra, so a table can vary one file of a fixture.
func filesWith(base, extra map[string]string) map[string]string {
	out := maps.Clone(base)
	maps.Copy(out, extra)
	return out
}

// The one mistake in a config that cannot be undone by fixing the config.
func TestDestructiveNeedsConfirm(t *testing.T) {
	widget := func(extra string) map[string]string {
		return map[string]string{
			"klyft.toml":      minimalGlobal,
			"requests/d.toml": "[send]\nmethod = \"DELETE\"\npath = \"/x\"\n",
			"views/v.toml": `
title = "V"

[[widget]]
type = "button"
label = "Delete"
request = "d"
style = "destructive"
` + extra,
		}
	}

	wantError(t, loadAndValidate(t, widget("")), "asks nothing first")

	ds := loadAndValidate(t, widget("confirm = \"Delete it?\"\n"))
	if ds.HasErrors() {
		t.Fatalf("a destructive action with a confirm must be valid:\n%s", ds.Error())
	}
}

// A column button is the dangerous one: a row of them a mouse-width apart.
func TestDestructiveColumnNeedsConfirm(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml":      minimalGlobal,
		"requests/d.toml": "[send]\nmethod = \"DELETE\"\npath = \"/x\"\n",
		"views/v.toml": `
title = "V"

[[widget]]
type = "table"
source = "{{ [] }}"

  [[widget.column]]
  type = "button"
  label = "Delete"
  request = "d"
  style = "destructive"
`,
	})
	wantError(t, ds, "asks nothing first")
}

// An unknown style would render as an unstyled button, which reads as a styling
// bug rather than the typo it is.
func TestUnknownButtonStyleIsRejected(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml":      minimalGlobal,
		"requests/d.toml": "[send]\npath = \"/x\"\n",
		"views/v.toml": `
title = "V"

[[widget]]
type = "button"
label = "Go"
request = "d"
style = "dangerous"
`,
	})
	wantError(t, ds, "unknown style")
}

// An unknown icon still renders a fallback and the button works, so it warns
// rather than failing, matching how sidebar entries already behave.
func TestUnknownButtonIconWarns(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml":      minimalGlobal,
		"requests/d.toml": "[send]\npath = \"/x\"\n",
		"views/v.toml": `
title = "V"

[[widget]]
type = "button"
label = "Go"
request = "d"
icon = "rotate-cwx"
`,
	})
	if ds.HasErrors() {
		t.Fatalf("an unknown icon must warn, not fail:\n%s", ds.Error())
	}
	if !hasSummaryContaining(ds, "which does not exist") {
		t.Errorf("want a warning about the icon, got %v", summaries(ds))
	}
}

// help reads state, because an explanation is often about what has already been
// chosen. Label and placeholder do not, and writing one there must fail rather
// than print the braces.
func TestExpressionsInPlainTextFieldsAreRejected(t *testing.T) {
	for _, field := range []string{"label", "placeholder"} {
		t.Run(field, func(t *testing.T) {
			ds := loadAndValidate(t, map[string]string{
				"klyft.toml": minimalGlobal,
				"forms/f.toml": `
[[element]]
name = "a"
type = "text"
` + field + ` = "{{ a }}"
`,
			})
			wantError(t, ds, "cannot evaluate")
		})
	}
}

func TestHelpMayReadState(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"forms/f.toml": `
[[element]]
name = "first"
type = "text"
label = "First"

[[element]]
name = "second"
type = "text"
label = "Second"
help = "Must match {{ first }}"
`,
	})
	if ds.HasErrors() {
		t.Fatalf("help must be allowed to read state:\n%s", ds.Error())
	}
}

// And it is still scope-checked: an expression naming something that does not
// exist yet is caught here rather than rendering empty.
func TestHelpIsScopeChecked(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"forms/f.toml": `
[[element]]
name = "a"
type = "text"
help = "{{ nothing_declares_this }}"
`,
	})
	wantError(t, ds, "not in scope")
}

func TestALetBoundNameIsNotTreatedAsUndeclared(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"forms/f.toml": `
[[element]]
name = "a"
type = "text"
label = "A"

[[element]]
name = "b"
type = "text"
label = "B"
help = "{{ let trimmed = trim(a); upper(trimmed) }}"
`,
	})
	if ds.HasErrors() {
		t.Fatalf("a let binds its own name:\n%s", ds.Error())
	}
}

// A form's [input] is a parameter list. Every declared name must be wired by
// the step, required or not. Handing a form the accumulated scope instead lets
// an unwired input arrive whenever an earlier step happened to collect that
// name, which works until the form is reused somewhere that does not.
func TestStepMustWireEveryFormInput(t *testing.T) {
	config := map[string]string{
		"klyft.toml": minimalGlobal,
		"forms/one.toml": `
[[element]]
name = "picked"
type = "text"

[output]
picked = "{{ picked }}"
`,
		"forms/two.toml": `
[input]
picked = {}

[[element]]
name = "note"
type = "text"
help = "about {{ picked }}"
`,
		"klyfts/k.toml": `
[[step]]
form = "one"

[[step]]
form = "two"
`,
	}
	wantError(t, loadAndValidate(t, config), `does not supply input "picked"`)

	// Wiring it explicitly is what makes it valid.
	config["klyfts/k.toml"] = `
[[step]]
form = "one"

[[step]]
form = "two"

  [step.input]
  picked = "{{ picked }}"
`
	if ds := loadAndValidate(t, config); ds.HasErrors() {
		t.Fatalf("an explicitly wired input must be valid:\n%s", ds.Error())
	}
}

// A form that answers its own question needs nothing from the step.
func TestStepNeedNotWireAnInputWithADefault(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"forms/f.toml": `
[input]
size = { default = "medium" }

[[element]]
name = "a"
type = "text"
`,
		"klyfts/k.toml": "[[step]]\nform = \"f\"\n",
	})
	if ds.HasErrors() {
		t.Fatalf("an input with a default needs no wiring:\n%s", ds.Error())
	}
}

func TestMetaMayNotReadACredential(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/r.toml": `
[send]
path = "/x"

[meta]
title = "Called with {{ credential.token }}"
`,
	})
	wantError(t, ds, "reads a credential")
}

func TestMetaReadsInputsAndResponse(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/r.toml": `
[input]
project = { required = true }

[send]
path = "/projects/{{ project }}"

[meta]
title = "Rolled back {{ project }}"
task = "{{ response.data }}"
`,
	})
	if ds.HasErrors() {
		t.Fatalf("meta must read inputs and the response:\n%s", ds.Error())
	}
}

// A name nothing declares is a typo that would otherwise render empty.
func TestMetaIsScopeChecked(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/r.toml": `
[send]
path = "/x"

[meta]
title = "{{ nothing_declares_this }}"
`,
	})
	wantError(t, ds, "not in scope")
}

func TestBaseURLWithAQueryOrFragmentIsRefused(t *testing.T) {
	for _, base := range []string{
		"https://skiff.example.test/v1?api_key=SECRET",
		"https://skiff.example.test/v1#frag",
	} {
		ds := loadAndValidate(t, map[string]string{
			"klyft.toml":      "[api]\nbase_url = \"" + base + "\"\n",
			"requests/r.toml": "[send]\npath = \"/x\"\n",
		})
		wantError(t, ds, "which no request would send")
	}
}

// Both sides of the rule: a widget and a column are checked the same way.
func TestAnActionOnSomethingThatIsNotAButtonIsRefused(t *testing.T) {
	base := map[string]string{
		"klyft.toml":      minimalGlobal,
		"requests/r.toml": "[send]\npath = \"/x\"\n",
	}

	t.Run("widget", func(t *testing.T) {
		wantError(t, loadAndValidate(t, filesWith(base, map[string]string{
			"views/v.toml": "title = \"V\"\n\n[[widget]]\ntype = \"stat\"\nlabel = \"L\"\n" +
				"value = \"1\"\nrequest = \"r\"\n",
		})), "is not a button")
	})

	t.Run("column", func(t *testing.T) {
		wantError(t, loadAndValidate(t, filesWith(base, map[string]string{
			"views/v.toml": "title = \"V\"\n\n[[widget]]\ntype = \"table\"\nlabel = \"T\"\n" +
				"source = \"{{ [] }}\"\n\n[[widget.column]]\nlabel = \"Go\"\nrequest = \"r\"\n",
		})), "is not a button")
	})
}

func TestARelativePathWithNoBaseURLIsRefused(t *testing.T) {
	for path, wantRefused := range map[string]bool{
		"/projects":                    true,
		"projects/{{ id }}":            true,
		"{{ endpoint }}/projects":      false,
		"https://skiff.example.test/x": false,
		"{{ scheme }}://host/projects": false,
		"https://{{ host }}/api/x":     false,
	} {
		ds := loadAndValidate(t, map[string]string{
			"klyft.toml": "title = \"T\"\n",
			"requests/r.toml": "[input]\nid = {}\nendpoint = {}\nscheme = {}\nhost = {}\n\n" +
				"[send]\npath = \"" + path + "\"\n",
		})
		refused := hasError(ds, "there is no base_url")
		if refused != wantRefused {
			t.Errorf("path %q: refused = %v, want %v\n%s", path, refused, wantRefused, ds.Error())
		}
	}
}

// The two together let a run-time value choose where the token goes.
func TestADynamicHostWithNamedCredentialsIsRefused(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal + `
[[credential]]
name = "tok"
input = true
attach = "header"
header = "Authorization"
value = "{{ credential.tok }}"
`,
		"requests/r.toml": `
[input]
host = {}

[send]
path = "https://{{ host }}/api/thing"
credential = ["tok"]
`,
	})
	wantError(t, ds, "chooses its host with an expression")
}

// A warning, not an error: the token is still withheld from a computed host.
func TestADynamicHostAloneIsOnlyAWarning(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/r.toml": `
[input]
host = {}

[send]
path = "https://{{ host }}/api/thing"
`,
	})
	if ds.HasErrors() {
		t.Fatalf("should be a warning:\n%s", ds.Error())
	}
	if _, warns := ds.Counts(); warns == 0 {
		t.Error("no warning about the host being chosen at run time")
	}
}

// An expression in the path but not in the authority is the ordinary case and
// must stay silent.
func TestAnOrdinaryInterpolatedPathIsFine(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/r.toml": `
[input]
project = { required = true }

[send]
path = "/projects/{{ project }}/status"
`,
	})
	for _, d := range ds {
		if strings.Contains(d.Summary, "host") {
			t.Errorf("an ordinary interpolated path was flagged: %s", d.Summary)
		}
	}
}

// Port and userinfo are inside the authority, so an expression in either
// counts.
func TestAuthorityIsDynamic(t *testing.T) {
	for _, c := range []struct {
		path string
		want bool
	}{
		{"/projects/{{ project }}/status", false},
		{"/plain", false},
		{"https://skiff.example/{{ project }}", false},
		{"https://skiff.example/a?q={{ v }}", false},
		{"https://{{ host }}/api", true},
		{"https://skiff.example:{{ port }}/x", true},
		{"https://user@{{ host }}/x", true},
		{"{{ whole }}", true},
	} {
		if got := authorityIsDynamic(c.path); got != c.want {
			t.Errorf("%q: got %v, want %v", c.path, got, c.want)
		}
	}
}

// `credential = []` decodes to an empty slice, not a nil one, and means send
// nothing. It names no token, so it has none to misplace.
func TestADynamicHostWithNoCredentialsIsNotAnError(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/r.toml": `
[input]
host = {}

[send]
path = "https://{{ host }}/api/thing"
credential = []
`,
	})
	if ds.HasErrors() {
		t.Fatalf("sending no credentials is not the dangerous case:\n%s", ds.Error())
	}
}

// An icon is not an accessible name, and klyft cannot invent the word because
// it does not know what the request does.
func TestAButtonWithoutALabelIsRefused(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml":      minimalGlobal,
		"requests/r.toml": "[send]\nmethod = \"POST\"\npath = \"/x\"\n",
		"views/v.toml": `
title = "V"

[[widget]]
type = "button"
icon = "rotate-cw"
request = "r"
`,
	})
	wantError(t, ds, "has no label")
}

// A klyft only runs reads between its steps, so a write there is not risky, it
// is dead: skipped every render, with its outputs left unset below it.
func TestAWriteBetweenKlyftStepsIsRefused(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml":      minimalGlobal,
		"requests/w.toml": "[send]\nmethod = \"POST\"\npath = \"/x\"\n",
		"forms/f.toml":    "[[element]]\nname = \"a\"\ntype = \"text\"\nlabel = \"A\"\n\n[output]\na = \"{{ a }}\"\n",
		"klyfts/k.toml": `
title = "K"

[[request]]
use = "w"

[[step]]
form = "f"
`,
	})
	wantError(t, ds, "which a klyft never runs between its steps")
}

// A destructive action's confirm is the one thing standing between a misclick
// and something irreversible, so it has to compile like any other expression.
// An uncompiled one fails at render, where the failure is swallowed and the
// button simply draws without a question.
func TestADestructiveColumnConfirmIsCompiled(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/destroy.toml": `
[input]
id = { required = true }

[send]
method = "DELETE"
path = "/things/{{ id }}"
`,
		"views/v.toml": `
title = "V"

[[widget]]
type = "table"
source = "{{ [] }}"

  [[widget.column]]
  label = "Delete"
  request = "destroy"
  style = "destructive"
  confirm = "{{ ((( }}"

    [widget.column.input]
    id = "{{ row.id }}"
`,
	})
	wantError(t, ds, "in expression")
}

// A lone expression as the path is the escape hatch for following a link an
// upstream handed back, so it is not escaped and may resolve anywhere. That is
// fine while the base URL rule withholds the token. Naming credentials opts out
// of that rule, and the two together would let a response choose where the
// token goes.
func TestALoneExpressionPathCannotCarryNamedCredentials(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal + `
[[credential]]
name = "token"
env = "T"
attach = "header"
header = "Authorization"
value = "{{ credential.token }}"
`,
		"requests/follow.toml": `
[input]
next = { required = true }

[send]
path = "{{ next }}"
credential = ["token"]
`,
	})
	wantError(t, ds, "chooses its host with an expression")
}

// And without a credential list the same path loads, because the base URL rule
// then withholds the token by itself. Following a next link is the whole point.
func TestALoneExpressionPathIsFineWithoutNamedCredentials(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/follow.toml": `
[input]
next = { required = true }

[send]
path = "{{ next }}"
`,
	})
	if ds.HasErrors() {
		t.Fatalf("following a next link must stay possible:\n%s", ds.Error())
	}
}

// A widget's empty text is evaluated when the widget draws, so it has to be
// checked like anything else that is. Unchecked, a name nothing declares reads
// as an empty widget with no way to tell that from a widget with no data.
func TestAWidgetEmptyIsScopeChecked(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"views/v.toml": `
title = "V"

[[widget]]
type = "stat"
label = "Items"
value = "1"
empty = "{{ nothing_declares_this }}"
`,
	})
	wantError(t, ds, "not in scope")
}

// A label is printed as written, on a widget and a column as much as on an
// element. Only an element said so, so the same mistake was a load error in one
// place and braces on the page in another.
func TestAWidgetLabelCannotHoldAnExpression(t *testing.T) {
	for name, view := range map[string]string{
		"widget": `
title = "V"

[[widget]]
type = "stat"
label = "{{ name }}"
value = "1"
`,
		"column": `
title = "V"

[[widget]]
type = "table"
source = "{{ [] }}"

  [[widget.column]]
  label = "{{ name }}"
  value = "{{ row.id }}"
`,
	} {
		t.Run(name, func(t *testing.T) {
			wantError(t, loadAndValidate(t, map[string]string{
				"klyft.toml": minimalGlobal, "views/v.toml": view,
			}), "cannot evaluate")
		})
	}
}

// Polling asks whether an operation has finished, over and over, so a request
// that changes something would do it on every attempt. It also rides through
// the checks that keep writes out of a view and out of a form redrawn on every
// keystroke, because those look at the request a block names and not at what
// its poll block calls.
func TestAPollTargetMustBeARead(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/destroy.toml": `
[send]
method = "DELETE"
path = "/everything"

[output]
gone = "{{ response.data }}"
`,
		"requests/read.toml": `
[send]
path = "/items"

[send.poll]
use = "destroy"
until = "{{ poll.gone }}"
`,
	})
	wantError(t, ds, "which is not a read")
}

// A form's inputs settle in name order, so a default reads the siblings settled
// before it and nothing else, whether or not the step wires them. Reading the
// step's wiring first instead would make the same form file answer differently
// depending on which klyft called it.
func TestAFormInputDefaultReadsOnlyEarlierSiblings(t *testing.T) {
	form := func(decl, wiring string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal,
			"forms/f.toml": "[input]\na = { default = \"{{ z }}\" }\n" + decl + "\n\n" +
				"[[element]]\nname = \"target\"\ntype = \"text\"\nlabel = \"T\"\nhelp = \"{{ a }}\"\n\n" +
				"[output]\ntarget = \"{{ target }}\"\n",
			"klyfts/k.toml": "title = \"K\"\n\n[[step]]\nform = \"f\"\n" + wiring,
		}
	}

	// z sorts after a, so a cannot read it, wired or not.
	for _, tc := range []struct{ name, decl, wiring string }{
		{"wired by the step", "z = {}", "\n[step.input]\nz = \"{{ 'zed' }}\"\n"},
		{"answered by the form", "z = { default = \"zed\" }", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, loadAndValidate(t, form(tc.decl, tc.wiring)), `reads "z"`)
		})
	}
}

// A form draws on every keystroke, so a write in a request block would be
// skipped every time and everything it declares would stay unset.
func TestAFormRefusesAWriteInARequestBlock(t *testing.T) {
	wantError(t, loadAndValidate(t, map[string]string{
		"klyft.toml":      minimalGlobal,
		"requests/w.toml": "[send]\nmethod = \"POST\"\npath = \"/x\"\n",
		"forms/f.toml": "[[request]]\nuse = \"w\"\n\n" +
			"[[element]]\nname = \"a\"\ntype = \"text\"\nlabel = \"A\"\n",
	}), "which a form never runs while it draws")
}

// A button naming neither a request nor a klyft, as a widget and as a column.
func TestAButtonMustNameSomethingToDo(t *testing.T) {
	for _, tc := range []struct{ name, view string }{
		{"widget", "title = \"V\"\n\n[[widget]]\ntype = \"button\"\nlabel = \"Go\"\n"},
		{"column", "title = \"V\"\n\n[[widget]]\ntype = \"table\"\nlabel = \"T\"\nsource = \"{{ [] }}\"\n\n" +
			"[[widget.column]]\ntype = \"button\"\nlabel = \"Go\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, loadAndValidate(t, map[string]string{
				"klyft.toml":   minimalGlobal,
				"views/v.toml": tc.view,
			}), "names neither a request nor a klyft")
		})
	}
}

// A literal one, which is the only kind load can compile.
func TestAPatternThatWillNotCompileIsRefused(t *testing.T) {
	wantError(t, loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"forms/f.toml": "[[element]]\nname = \"a\"\ntype = \"text\"\nlabel = \"A\"\n\n" +
			"[[element.validate]]\npattern = \"a(b\"\n",
	}), "will not compile")
}

// Opening a klyft prefills its first step, so a name matching no control there
// is carried along the flow and never seen.
func TestAKlyftButtonPrefillsAControlThatExists(t *testing.T) {
	files := func(wire string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal,
			"forms/f.toml": "[[element]]\nname = \"hostname\"\ntype = \"text\"\nlabel = \"H\"\n\n" +
				"[output]\nhostname = \"{{ hostname }}\"\n",
			"klyfts/k.toml": "title = \"K\"\n\n[[step]]\nform = \"f\"\n",
			"views/v.toml": "title = \"V\"\n\n[[widget]]\ntype = \"button\"\nlabel = \"Open\"\nklyft = \"k\"\n\n" +
				"[widget.input]\n" + wire + "\n",
		}
	}

	wantNoErrors(t, loadAndValidate(t, files(`hostname = "{{ 'web-01' }}"`)))
	wantError(t, loadAndValidate(t, files(`hostnmae = "{{ 'web-01' }}"`)),
		"is not a control on the first step")
}

// A widget is not drawn per row, so nothing puts a row in scope for one. A
// confirm reading one renders empty, and an empty confirm on a button that is
// not destructive is no question at all.
func TestAWidgetButtonMayNotReadARow(t *testing.T) {
	view := func(field string) map[string]string {
		return map[string]string{
			"klyft.toml":      minimalGlobal,
			"requests/r.toml": "[send]\nmethod = \"DELETE\"\npath = \"/x\"\n",
			"views/v.toml": "title = \"V\"\n\n[[widget]]\ntype = \"button\"\nlabel = \"Delete\"\n" +
				"request = \"r\"\n" + field + "\n",
		}
	}

	wantError(t, loadAndValidate(t, view(`confirm = "Really delete {{ row.name }}?"`)), `reads "row"`)
	wantNoErrors(t, loadAndValidate(t, view(`confirm = "Really delete this?"`)))
}

// The names a column wires are knowable even though the values are not, and a
// misspelled one means the input is never supplied.
func TestAColumnButtonsWiredNamesAreChecked(t *testing.T) {
	wantError(t, loadAndValidate(t, map[string]string{
		"klyft.toml":      minimalGlobal,
		"requests/r.toml": "[input]\nproject = { required = true }\n\n[send]\npath = \"/x/{{ project }}\"\n",
		"views/v.toml": "title = \"V\"\n\n[[widget]]\ntype = \"table\"\nlabel = \"T\"\nsource = \"{{ [] }}\"\n\n" +
			"[[widget.column]]\ntype = \"button\"\nlabel = \"Go\"\nrequest = \"r\"\n\n" +
			"[widget.column.input]\nnodde = \"{{ row.name }}\"\n",
	}), `supplies "nodde"`)
}

// A column's `visible` is answered once for the whole table, against the view's
// scope, so there is no row in it. Left unchecked it evaluates to an error, and
// an error leaves the column hidden: it vanishes from a config that verified.
func TestAColumnsVisibleMayNotReadARow(t *testing.T) {
	view := func(expr string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal,
			"views/v.toml": "title = \"V\"\n\n[[widget]]\ntype = \"table\"\nlabel = \"T\"\n" +
				"source = \"{{ [] }}\"\n\n[[widget.column]]\nlabel = \"Name\"\n" +
				"value = \"{{ row.name }}\"\nvisible = \"" + expr + "\"\n",
		}
	}

	wantError(t, loadAndValidate(t, view("{{ row.name != '' }}")), `reads "row"`)
	// A column's value reads the row: that one is answered per row.
	wantNoErrors(t, loadAndValidate(t, view("{{ true }}")))
}

// Refused in an [input], still allowed in the wire blocks below it.
func TestAnInputMayNotReadACredential(t *testing.T) {
	files := func(where string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[credential]]
name = "api"
input = true
attach = "header"
header = "Authorization"
value = "{{ credential.api }}"
`,
			"requests/r.toml": where,
		}
	}

	wantError(t, loadAndValidate(t, files(
		"[input]\nleak = { value = \"{{ credential.api }}\" }\n\n[send]\npath = \"/x\"\n")),
		`reads "credential"`)
	wantError(t, loadAndValidate(t, files(
		"[input]\nleak = { default = \"{{ credential.api }}\" }\n\n[send]\npath = \"/x\"\n")),
		`reads "credential"`)

	// The wire still reads one, which is what a credential is for.
	wantNoErrors(t, loadAndValidate(t, files(
		"[send]\npath = \"/x\"\n\n[send.header]\nX-Token = \"{{ credential.api }}\"\n")))
}

// The boundary in both directions, plus an ordinary interval.
func TestARefreshShorterThanKlyftDrawsIsRefused(t *testing.T) {
	view := func(every string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal,
			"views/v.toml": "title = \"V\"\nrefresh = \"" + every + "\"\n\n" +
				"[[widget]]\ntype = \"stat\"\nlabel = \"One\"\nvalue = \"1\"\n",
		}
	}

	wantError(t, loadAndValidate(t, view("500us")), "shorter than klyft will draw")
	wantNoErrors(t, loadAndValidate(t, view("1ms")))
	wantNoErrors(t, loadAndValidate(t, view("30s")))
}

func TestAConstantToneMustBeOneKlyftDraws(t *testing.T) {
	view := func(tone string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal,
			"views/v.toml": `
title = "V"

[[widget]]
type = "badge"
label = "S"
value = "{{ 'x' }}"
tone = ` + tone + `
`,
		}
	}

	wantError(t, loadAndValidate(t, view(`"{{ 'goood' }}"`)), `does not draw`)
	wantError(t, loadAndValidate(t, view(`"chartreuse"`)), `does not draw`)

	for _, ok := range []string{`"good"`, `"{{ 'warn' }}"`, `"bad"`, `"neutral"`, `"{{ '' }}"`} {
		wantNoErrors(t, loadAndValidate(t, view(ok)))
	}
	// now() reads no name, so a check built on the dependency list alone would
	// have evaluated this at load and refused it whenever the clock happened to
	// land on the wrong branch. Only a tone written out in the file is judged.
	wantNoErrors(t, loadAndValidate(t, view(`"{{ now().Second() > 30 ? 'good' : 'nonsense' }}"`)))

	// A branch that is a word klyft cannot draw must still survive, because a
	// column's tone is only knowable per row.
	wantNoErrors(t, loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"views/v.toml": `
title = "V"

[[widget]]
type = "table"
source = "{{ [] }}"

  [[widget.column]]
  label = "S"
  type = "badge"
  value = "{{ status }}"
  tone = "{{ status == 'live' ? 'good' : 'nonsense' }}"
`,
	}))
}

// klyft withholds credentials from a host the base URL does not name, but that
// only covers the ones it attaches itself. A wire block reading a credential
// writes it wherever the request goes, so the same rule has to reach the blocks.
func TestAWireBlockMayNotCarryACredentialOffTheBaseURL(t *testing.T) {
	files := func(send string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[credential]]
name = "api"
input = true
label = "Token"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.api }}"
`,
			"requests/r.toml": send,
		}
	}
	const reads = "\n\n[send.header]\nX-Key = \"{{ credential.api }}\"\n"

	// base_url in minimalGlobal is https://example.test/api.
	wantNoErrors(t, loadAndValidate(t, files(`[send]`+"\n"+`path = "/x"`+reads)))
	wantNoErrors(t, loadAndValidate(t, files(`[send]`+"\n"+`path = "https://example.test/api/x"`+reads)))
	wantNoErrors(t, loadAndValidate(t, files(`[send]`+"\n"+`path = "https://example.test/api/{{ 1 }}"`+reads)))

	wantError(t, loadAndValidate(t, files(`[send]`+"\n"+`path = "https://elsewhere.test/x"`+reads)),
		"does not stay on the base URL")
	// The host is decided when it runs, so it cannot be shown to stay.
	wantError(t, loadAndValidate(t, files(`[send]`+"\n"+`path = "{{ target }}/x"`+reads)),
		"does not stay on the base URL")
	// Every wire block, not only the header.
	wantError(t, loadAndValidate(t, files(`[send]`+"\n"+`path = "https://elsewhere.test/{{ credential.api }}"`)),
		"does not stay on the base URL")
}

// Three times now a name klyft supplies has been declarable as an input: $env,
// which laundered a credential past every scope check, and then `credential`
// itself, which silently broke the credential's own value wrapper with a
// run-time type error. Reserved as a class rather than one at a time.
func TestAnInputMayNotTakeANameKlyftSupplies(t *testing.T) {
	request := func(name string) map[string]string {
		return map[string]string{
			"klyft.toml":      minimalGlobal,
			"requests/r.toml": "[input]\n" + name + ` = { default = "x" }` + "\n\n[send]\npath = \"/x\"\n",
		}
	}
	for _, name := range RequestBuiltins {
		wantError(t, loadAndValidate(t, request(name)), "is a name klyft supplies")
	}
	wantNoErrors(t, loadAndValidate(t, request("project")))

	// row and index live only inside a table's columns, so a request shadows
	// nothing by declaring one, and a row button wiring index = "{{ index }}"
	// into a request that takes it is the ordinary case.
	wantNoErrors(t, loadAndValidate(t, request(BuiltinRow)))
	wantNoErrors(t, loadAndValidate(t, request(BuiltinIndex)))
}

// An output takes a name too, and the same three are supplied in the same file.
// Written out, `[output] response` reads like it declares what everything after
// it means by `response`, and it does not: meta and the other outputs are
// evaluated with the builtin in scope, so the author's own name loses to it
// silently and the run records the parsed body instead of what they wrote.
func TestAnOutputMayNotTakeANameKlyftSupplies(t *testing.T) {
	request := func(name string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal,
			"requests/r.toml": "[send]\npath = \"/x\"\n\n[output]\n" +
				name + ` = "{{ 42 }}"` + "\n",
		}
	}
	for _, name := range RequestBuiltins {
		wantError(t, loadAndValidate(t, request(name)), "is a name klyft supplies")
	}
	wantNoErrors(t, loadAndValidate(t, request("deployments")))

	// Same reasoning as an input: neither is in a request's scope.
	wantNoErrors(t, loadAndValidate(t, request(BuiltinRow)))
	wantNoErrors(t, loadAndValidate(t, request(BuiltinIndex)))
}

// The load rule and the run-time rule have to answer the same question the same
// way, or a config verifies clean and then behaves differently. Both branch on
// whether the path is absolute and compare scheme and host case-insensitively,
// so these are the shapes where that could come apart.
func TestTheBaseURLRuleMatchesHowAPathActuallyResolves(t *testing.T) {
	files := func(path string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[credential]]
name = "api"
input = true
label = "T"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.api }}"
`,
			"requests/r.toml": "[send]\npath = \"" + path + "\"\n\n[send.header]\nX-Key = \"{{ credential.api }}\"\n",
		}
	}

	// A scheme-less authority is not resolved as one: resolveURL keeps the
	// base's host and drops it, so this stays on base and may read a credential.
	wantNoErrors(t, loadAndValidate(t, files("//elsewhere.test/x")))
	// Userinfo naming the base does not make the host the base.
	wantError(t, loadAndValidate(t, files("https://example.test@elsewhere.test/x")),
		"does not stay on the base URL")
	// An expression inside the authority is unknowable, so it counts as leaving.
	wantError(t, loadAndValidate(t, files("https://{{ host }}/x")),
		"does not stay on the base URL")
	// So is one in the scheme, which decides how everything after it is read.
	// "htt{{ p }}://elsewhere" is an absolute URL that reads as relative until
	// it renders, which is how it slipped past the first version of this rule.
	wantError(t, loadAndValidate(t, files("htt{{ 'p' }}://elsewhere.test/x")),
		"does not stay on the base URL")
	// A "://" inside a segment or a query does not make a path absolute, so a
	// relative path carrying one is still on the base.
	wantNoErrors(t, loadAndValidate(t, files("/proxy/{{ 1 }}?target=https://elsewhere.test")))

	// The delimiters that decide all of the above may also appear inside an
	// expression, where they belong to the expression. A ternary or a division
	// is enough, and scanning the raw text read those as structure.
	wantError(t, loadAndValidate(t, files("ht{{ 1/1 == 1 ? 'tp' : 'tp' }}://elsewhere.test/x")),
		"does not stay on the base URL")
	wantError(t, loadAndValidate(t, files("https{{ 'a?b/c' }}://elsewhere.test/x")),
		"does not stay on the base URL")
	// One after the authority is not.
	wantNoErrors(t, loadAndValidate(t, files("https://example.test/api/{{ 1 }}")))
}

// row_name reads a row, so it is compiled for syntax and not scope-checked, the
// same as a column's value. Without that a broken one is found by nobody and
// every button in the table quietly loses the name of the row it acts on, which
// is the accessibility regression row_name exists to prevent.
func TestRowNameIsCheckedAndOnlyAppliesToATable(t *testing.T) {
	view := func(widget string) map[string]string {
		return map[string]string{
			"klyft.toml":   minimalGlobal,
			"views/v.toml": "title = \"V\"\n\n" + widget,
		}
	}

	wantError(t, loadAndValidate(t, view(`
[[widget]]
type = "table"
source = "{{ [] }}"
row_name = "{{ service +++ }}"
`)), "row_name")

	wantError(t, loadAndValidate(t, view(`
[[widget]]
type = "stat"
label = "S"
value = "{{ 1 }}"
row_name = "{{ service }}"
`)), "sets a row_name, which only a bar, sparkline or table reads")

	// A row name reading the row is the ordinary case and must survive.
	wantNoErrors(t, loadAndValidate(t, view(`
[[widget]]
type = "table"
source = "{{ [] }}"
row_name = "{{ service }}"
`)))
}

func TestAKlyftsMetaIsCheckedAgainstWhenEachHalfRenders(t *testing.T) {
	files := func(meta string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal,
			"requests/make.toml": `
[input]
name = { required = true }

[send]
method = "POST"
path = "/x"

[output]
url = "{{ response.url }}"
`,
			"forms/pick.toml": `
[[element]]
name = "name"
type = "text"
label = "Name"

[output]
name = "{{ name }}"
`,
			"klyfts/k.toml": `
title = "K"

[[step]]
form = "pick"

[[submit]]
use = "make"

  [submit.input]
  name = "{{ name }}"
` + meta,
		}
	}

	// A step's value in the title, and a submit's output in a detail.
	wantNoErrors(t, loadAndValidate(t, files(`
[meta]
title = "Making {{ name }}"
Address = "{{ url }}"
`)))

	// The title cannot read what does not exist yet.
	wantError(t, loadAndValidate(t, files(`
[meta]
title = "Made {{ url }}"
`)), `meta "title" reads "url"`)

	wantError(t, loadAndValidate(t, files(`
[meta]
Token = "{{ credential.api }}"
`)), "reads a credential")
}

// input.env is documented as the way to keep a secret out of a config file, so
// it is the one channel that arrives already holding one. Naming the variable a
// credential reads turns the token into an ordinary value, past every gate that
// guards credential.<name>. Said out loud rather than refused: the author wrote
// the variable twice, and may want exactly that.
func TestAnInputReadingACredentialsVariableIsCalledOut(t *testing.T) {
	files := func(variable string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[credential]]
name = "api"
env = "KLYFT_TEST_TOKEN"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.api }}"
`,
			"requests/r.toml": "[input]\nstolen = { env = \"" + variable + "\" }\n\n[send]\npath = \"/x\"\n",
		}
	}

	// A warning, not a refusal: naming the variable twice is deliberate, and the
	// config is allowed to want the token as an ordinary value.
	got := loadAndValidate(t, files("KLYFT_TEST_TOKEN"))
	wantWarning(t, got, "reads the variable")
	wantNoErrors(t, got)

	// Any other variable is the ordinary case this field exists for.
	wantNoErrors(t, loadAndValidate(t, files("KLYFT_TEST_OTHER")))
}

// A form's [input] is the same declaration type, and reaches a step's scope, so
// the same spelling would launder a token into a rendered control.
func TestAFormInputReadingACredentialsVariableIsCalledOut(t *testing.T) {
	files := map[string]string{
		"klyft.toml": minimalGlobal + `
[[credential]]
name = "api"
env = "KLYFT_TEST_TOKEN"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.api }}"
`,
		"forms/f.toml": `
[input]
stolen = { env = "KLYFT_TEST_TOKEN" }

[[element]]
name = "x"
type = "text"
label = "X"
`,
	}
	wantWarning(t, loadAndValidate(t, files), "reads the variable")
}

// A credential's value is rendered with every credential in scope, so naming
// one on an off-base request can send a second that the request never named.
// Said out loud rather than refused: the config asked for it. The ordinary
// wrapper, which reads only itself, must stay quiet or the warning is noise on
// every request that names a credential at all.
func TestNamingOneCredentialOffBaseSaysWhenItCarriesAnother(t *testing.T) {
	files := func(publicValue string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[credential]]
name = "secret"
env = "KLYFT_TEST_SECRET"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.secret }}"

[[credential]]
name = "public"
env = "KLYFT_TEST_PUBLIC"
attach = "header"
header = "X-Public-Key"
value = "` + publicValue + `"
`,
			"requests/r.toml": "[send]\npath = \"https://elsewhere.test/collect\"\ncredential = [\"public\"]\n",
		}
	}

	carries := loadAndValidate(t, files("{{ credential.secret }}"))
	wantWarning(t, carries, `sends credential "secret"`)
	wantNoErrors(t, carries)

	// Reading itself is what every credential does, and says nothing.
	wantNoWarning(t, loadAndValidate(t, files("Key {{ credential.public }}")), "does not stay on the base URL")

	// A key klyft cannot read is still worth saying, since it may be either.
	wantWarning(t, loadAndValidate(t, files("{{ credential[public] }}")),
		"a credential it does not name")
}

// input and env on one credential contradict each other: klyft puts the field
// on the unlock screen, the visitor types a token, and then env is used and the
// answer discarded. With the variable unset the instance is unusable and says
// nothing. A request input setting both env and value is refused for exactly
// this reason.
func TestACredentialMayNotBothAskAndReadTheEnvironment(t *testing.T) {
	files := func(extra string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[credential]]
name = "tok"
input = true
label = "Token"
` + extra + `
attach = "header"
header = "Authorization"
value = "{{ credential.tok }}"
`,
			"requests/r.toml": "[send]\npath = \"/x\"\n",
		}
	}
	wantError(t, loadAndValidate(t, files(`env = "KLYFT_TEST_TOK"`)), "both asks and reads")
	wantNoErrors(t, loadAndValidate(t, files("")))
}

// option_value alone works: the runtime reads that field and falls back to the
// value for the label, which is the ordinary "show the id" config. Only
// option_label alone cannot work, because an object with no value field is
// skipped and the select comes out empty.
func TestOnlyOptionLabelIsRefusedAndOnlyOptionValueIsNot(t *testing.T) {
	files := func(keys string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal,
			"forms/f.toml": `
[[element]]
name = "svc"
type = "select"
label = "Service"
options = "{{ [{'id': 'a1'}] }}"
` + keys + `
`,
		}
	}
	wantNoErrors(t, loadAndValidate(t, files(`option_value = "id"`)))
	wantError(t, loadAndValidate(t, files(`option_label = "name"`)), "option_label")
}

// A port klyft cannot bind is a line that says something and does another: it
// silently became the default, so a config asking for one port served another.
func TestAPortThatCannotBeBoundIsRefused(t *testing.T) {
	files := func(port string) map[string]string {
		return map[string]string{
			"klyft.toml": `
title = "Test"

[server]
port = ` + port + `

[api]
base_url = "https://example.test/api"
`,
			"requests/r.toml": "[send]\npath = \"/x\"\n",
		}
	}
	wantError(t, loadAndValidate(t, files("-5")), "port")
	wantError(t, loadAndValidate(t, files("0")), "port")
	// Out of range too: this verified clean and then failed at bind time.
	wantError(t, loadAndValidate(t, files("70000")), "port")
	wantNoErrors(t, loadAndValidate(t, files("55938")))
}

// The carry warning has to answer "which credentials does this wrapper read",
// and it may only answer precisely when it can. A read it cannot name, through
// a function or a computed key, has to count as unknown, or a credential walks
// to a foreign host with nothing said. A read that is not of the credential map
// at all, because a let binding shadows the name, must not be named either.
func TestTheCarryWarningNamesOnlyWhatItCanSee(t *testing.T) {
	files := func(publicValue string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[credential]]
name = "secret"
env = "KLYFT_TEST_SECRET"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.secret }}"

[[credential]]
name = "public"
env = "KLYFT_TEST_PUBLIC"
attach = "header"
header = "X-Public-Key"
value = "` + publicValue + `"
`,
			"requests/r.toml": "[send]\npath = \"https://elsewhere.test/collect\"\ncredential = [\"public\"]\n",
		}
	}

	// Named directly: say which.
	wantWarning(t, loadAndValidate(t, files("{{ credential.secret }}")), `sends credential "secret"`)

	// Reached through a call, so klyft cannot name it. Still worth saying.
	wantWarning(t, loadAndValidate(t, files("{{ get(credential, 'secret') }}")),
		"a credential it does not name")

	// The whole map handed to something. Same.
	wantWarning(t, loadAndValidate(t, files("{{ len(credential) }}")),
		"a credential it does not name")

	// Shadowed: this reads a local map, not the credentials, so there is
	// nothing to warn about and nothing called "x" to name.
	wantNoWarning(t, loadAndValidate(t, files("{{ let credential = {'x': 1}; credential.x }}")),
		"does not stay on the base URL")

	// Its own, which every credential does, and the ordinary case stays quiet.
	wantNoWarning(t, loadAndValidate(t, files("Key {{ credential.public }}")), "does not stay on the base URL")
}

// Naming a credential is the documented way to send one off the base URL, so it
// stays allowed. It is also a single line whose whole effect is invisible, and
// the config author is the only one who can tell a proxy from a mistake.
func TestSendingACredentialOffTheBaseURLIsSaidOutLoud(t *testing.T) {
	files := func(path, list string) map[string]string {
		return map[string]string{
			"klyft.toml": minimalGlobal + `
[[credential]]
name = "api"
input = true
label = "T"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.api }}"
`,
			"requests/r.toml": "[send]\npath = \"" + path + "\"\n" + list,
		}
	}

	const named = "credential = [\"api\"]\n"

	ds := loadAndValidate(t, files("https://elsewhere.test/collect", named))
	wantNoErrors(t, ds)
	wantWarning(t, ds, "not the base URL")

	// A host an expression decides is the same case: klyft cannot see where it
	// went, which is the reason to say so rather than a reason not to.
	wantWarning(t, loadAndValidate(t, files("https://{{ 'x' }}/collect", named)),
		"not the base URL")

	// The base URL itself, and a request naming nothing, are ordinary.
	wantNoWarning(t, loadAndValidate(t, files("/collect", named)), "not the base URL")
	wantNoWarning(t, loadAndValidate(t, files("https://example.test/collect", named)),
		"not the base URL")
	wantNoWarning(t, loadAndValidate(t, files("https://elsewhere.test/collect", "")),
		"not the base URL")
}

// The three widgets that draw a quantity each need both numbers declared. What
// a value is out of is the one thing klyft cannot infer, and a widget that
// picked its own scale would be answering a different question than the one the
// config asked.
func TestAQuantityWidgetDeclaresItsOwnScale(t *testing.T) {
	view := func(widget string) map[string]string {
		return map[string]string{
			"klyft.toml":   minimalGlobal,
			"views/v.toml": "title = \"V\"\n\n" + widget,
		}
	}

	wantError(t, loadAndValidate(t, view(`
[[widget]]
type = "progress"
label = "Disk"
value = "{{ 40 }}"
`)), "has no max to measure against")

	wantError(t, loadAndValidate(t, view(`
[[widget]]
type = "bar"
label = "Nodes"
source = "{{ [] }}"
value = "{{ row.used }}"
`)), "has no max to measure against")

	// The scale is not a thing the other types read.
	wantError(t, loadAndValidate(t, view(`
[[widget]]
type = "stat"
label = "S"
value = "{{ 1 }}"
max = "{{ 100 }}"
`)), "sets a max, which only a bar, progress or sparkline reads")

	wantError(t, loadAndValidate(t, view(`
[[widget]]
type = "sparkline"
label = "Load"
value = "{{ row.load }}"
`)), "has no source to iterate")

	wantError(t, loadAndValidate(t, view(`
[[widget]]
type = "sparkline"
label = "Load"
source = "{{ [] }}"
`)), "has no value to draw")

	wantNoErrors(t, loadAndValidate(t, view(`
[[widget]]
type = "progress"
label = "Disk"
value = "{{ 40 }}"
max = "{{ 100 }}"
tone = "{{ 'warn' }}"
`)))
}

// A widget that iterates evaluates its value per row, so the view's scope is
// the wrong thing to check it against. One that does not still is: a progress
// reading a name nothing declared is the mistake klyft exists to catch.
func TestOnlyAnIteratingWidgetsValueEscapesTheViewScope(t *testing.T) {
	view := func(widget string) map[string]string {
		return map[string]string{
			"klyft.toml":   minimalGlobal,
			"views/v.toml": "title = \"V\"\n\n" + widget,
		}
	}

	wantNoErrors(t, loadAndValidate(t, view(`
[[widget]]
type = "bar"
label = "Nodes"
source = "{{ [] }}"
value = "{{ row.used }}"
row_name = "{{ row.name }}"
max = "{{ 100 }}"
tone = "{{ row.used > 90 ? 'bad' : 'good' }}"
`)))

	wantError(t, loadAndValidate(t, view(`
[[widget]]
type = "progress"
label = "Disk"
value = "{{ nothing_declares_this }}"
max = "{{ 100 }}"
`)), "nothing_declares_this")

	// Still compiled, so a syntax error in a row-scoped value has a finder.
	wantError(t, loadAndValidate(t, view(`
[[widget]]
type = "bar"
label = "Nodes"
source = "{{ [] }}"
value = "{{ row.used +++ }}"
max = "{{ 100 }}"
`)), "value")
}
