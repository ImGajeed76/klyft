package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestShippedExamplesLoad guards the configs in examples/, which are both the
// docs' worked example and the closest thing to a real-world config in the repo.
//
// An example that has drifted out of step with the loader is worse than no
// example: it is the first thing someone copies. This is committed config, not
// a fixture under tmp/, so it is safe for a test to read.
//
// LoadAndValidate, not Load. Load only decodes, so a test built on it passes an
// example with names nothing declares and a tone klyft cannot draw, which is
// exactly what this exists to catch.
func TestShippedExamplesLoad(t *testing.T) {
	examples := []string{"skiff"}

	for _, name := range examples {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join("..", "..", "examples", name)

			cfg, diags, err := LoadAndValidate(root)
			if err != nil {
				t.Fatalf("LoadAndValidate: %v", err)
			}
			if diags.HasErrors() {
				t.Fatalf("example config has errors:\n%s", diags.Error())
			}
			// The example sets a shadcn preset, and every preset names a web
			// font and a chart palette klyft has no use for, so it always
			// reports what it ignored. Any other warning is a real one.
			for _, d := range diags {
				if !strings.Contains(d.Summary, "preset") {
					t.Errorf("unexpected warning: %s", d.Summary)
				}
			}

			if len(cfg.Request) == 0 {
				t.Error("expected the example to define requests")
			}
			if cfg.Global.TitleOrDefault() == "" {
				t.Error("expected the example to set a title")
			}
		})
	}
}

// TestActionFieldsPromote pins that an embedded Action decodes as flat keys.
//
// Column and Widget share the button fields by embedding rather than repeating
// them, which only works because the TOML decoder promotes embedded struct
// fields into the parent table. That is library behaviour, so it is pinned here
// rather than assumed.
func TestActionFieldsPromote(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"views/v.toml": `
title = "V"

[[widget]]
type = "table"
span = 6
source = "{{ deployments }}"

  [[widget.column]]
  label = "Roll back"
  type = "button"
  request = "rollback"
  confirm = "Roll back {{ name }}?"

    [widget.column.input]
    version = "{{ version }}"
`,
	})

	cfg, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diags.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", diags.Error())
	}

	cols := cfg.View["v"].Widget[0].Column
	if len(cols) != 1 {
		t.Fatalf("got %d columns, want 1", len(cols))
	}

	col := cols[0]
	if col.Request != "rollback" {
		t.Errorf("Request: got %q, want %q", col.Request, "rollback")
	}
	if !col.IsSet() {
		t.Error("IsSet should be true when a request is named")
	}
	if got := col.Confirm.String(); got != "Roll back {{ name }}?" {
		t.Errorf("Confirm: got %q", got)
	}
	if got := col.Input["version"]; got != "{{ version }}" {
		t.Errorf("Input[version]: got %q", got)
	}
}

// TestEmbeddedActionKeysAreKnown checks that key suggestions see through the
// embedding, so a mistyped "requst" on a column still gets a hint.
func TestEmbeddedActionKeysAreKnown(t *testing.T) {
	keys := viewKeys()

	for _, want := range []string{"request", "klyft", "confirm", "input"} {
		var found bool
		for _, k := range keys {
			if k == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("embedded Action key %q missing from the view key set", want)
		}
	}
}
