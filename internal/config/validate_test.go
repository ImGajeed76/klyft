package config

import (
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
vmid = { required = true }

[send]
method = "POST"
path = "/clone"

[send.body]
newid = "{{ vmid }}"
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
  vmid = "{{ vmid }}"
`,
	})

	wantError(t, ds, `reads "vmid", which is not in scope here`)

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
		"requests/list-nodes.toml": `
[send]
path = "/nodes"

[output]
nodes = "{{ response.data }}"
`,
	}

	t.Run("reading below the request is fine", func(t *testing.T) {
		files := maps(base, map[string]string{
			"forms/f.toml": `
[[request]]
use = "list-nodes"

[[element]]
name = "node"
type = "select"
label = "Node"
options = "{{ nodes }}"
`,
		})
		wantNoErrors(t, loadAndValidate(t, files))
	})

	t.Run("reading above the request is not", func(t *testing.T) {
		files := maps(base, map[string]string{
			"forms/f.toml": `
[[element]]
name = "node"
type = "select"
label = "Node"
options = "{{ nodes }}"

[[request]]
use = "list-nodes"
`,
		})
		wantError(t, loadAndValidate(t, files), `reads "nodes", which is not in scope here`)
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
node = { required = true }

[send]
path = "/x/{{ node }}"
`,
				"forms/f.toml": "[[request]]\nuse = \"r\"\n",
			},
			want: `does not supply required input "node"`,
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
		`node = { required = true, default = "panther" }`,
		`node = { required = true, value = "panther" }`,
		`node = { required = true, env = "KLYFT_NODE" }`,
	} {
		t.Run(satisfier, func(t *testing.T) {
			wantNoErrors(t, loadAndValidate(t, map[string]string{
				"klyft.toml":      minimalGlobal,
				"requests/r.toml": "[input]\n" + satisfier + "\n\n[send]\npath = \"/x/{{ node }}\"\n",
				"forms/f.toml":    "[[request]]\nuse = \"r\"\n",
			}))
		})
	}
}

func TestWidgetOverlap(t *testing.T) {
	tests := []struct {
		name    string
		widgets string
		want    string // empty means no error expected
	}{
		{
			name: "no overlap",
			widgets: `
[[widget]]
type = "stat"
from = "A1"
to = "C2"
value = "1"

[[widget]]
type = "stat"
from = "D1"
to = "F2"
value = "2"
`,
		},
		{
			name: "overlap with no conditions",
			widgets: `
[[widget]]
type = "stat"
from = "A1"
to = "C2"
value = "1"

[[widget]]
type = "stat"
from = "B1"
to = "D2"
value = "2"
`,
			want: "occupy the same cells",
		},
		{
			// The case the prover exists for: one variable selecting which of
			// several widgets shows.
			name: "provably exclusive conditions are allowed",
			widgets: `
[[widget]]
type = "stat"
from = "A1"
to = "C2"
value = "1"
visible = "{{ mode == 'vms' }}"

[[widget]]
type = "stat"
from = "A1"
to = "C2"
value = "2"
visible = "{{ mode == 'lxc' }}"
`,
		},
		{
			// Genuinely exclusive to a human, but not in the subset klyft can
			// reason about. Reported as unproven, which is different from wrong.
			name: "unprovable conditions are reported honestly",
			widgets: `
[[widget]]
type = "stat"
from = "A1"
to = "C2"
value = "1"
visible = "{{ count > 3 }}"

[[widget]]
type = "stat"
from = "A1"
to = "C2"
value = "2"
visible = "{{ count <= 3 }}"
`,
			want: "may be visible in the same cells",
		},
		{
			name: "one conditional, one always visible",
			widgets: `
[[widget]]
type = "stat"
from = "A1"
to = "C2"
value = "1"

[[widget]]
type = "stat"
from = "A1"
to = "C2"
value = "2"
visible = "{{ mode == 'lxc' }}"
`,
			want: "may be visible in the same cells",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ds := loadAndValidate(t, map[string]string{
				"klyft.toml":   minimalGlobal,
				"views/v.toml": "title = \"V\"\ngrid_scale = 12\n\n[[request]]\nuse = \"r\"\n" + tt.widgets,
				"requests/r.toml": `
[send]
path = "/x"

[output]
mode = "{{ response.mode }}"
count = "{{ response.count }}"
`,
			})

			if tt.want == "" {
				wantNoErrors(t, ds)
				return
			}
			wantError(t, ds, tt.want)
		})
	}
}

func TestWidgetOutOfBounds(t *testing.T) {
	ds := loadAndValidate(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"views/v.toml": `
title = "V"
grid_scale = 12

[[widget]]
type = "stat"
from = "K1"
to = "P2"
value = "1"
`,
	})
	wantError(t, ds, "runs past the grid")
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
			name: "only one of option_value and option_label",
			element: "[[element]]\nname = \"a\"\ntype = \"select\"\n" +
				"options = \"{{ [1,2] }}\"\noption_value = \"id\"\n",
			want: "sets only one of option_value and option_label",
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

// maps merges file maps so a test can vary one file against a fixed base.
func maps(base, extra map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}
