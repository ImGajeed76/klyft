package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The exit codes are a documented contract (docs/reference/cli.md): 0 for
// success, 1 for a config klyft refuses, 2 for a command line it cannot read.
// Anything scripting klyft depends on them, and nothing checked them.
//
// Only the commands that neither listen nor need root are exercised. serve and
// install are deliberately absent: one blocks, and the other writes into /etc.
func TestExitCodes(t *testing.T) {
	good := writeConfig(t, `
title = "T"

[api]
base_url = "https://example.test/v1"

[[sidebar]]
view = "v"
`, `
title = "V"

[[widget]]
type = "stat"
label = "N"
value = "{{ 1 }}"
`)

	bad := writeConfig(t, `
title = "T"

[api]
base_url = "https://example.test/v1"

[[sidebar]]
view = "v"
`, `
title = "V"

[[widget]]
type = "stat"
label = "N"
value = "{{ nothing_declares_this }}"
`)

	for _, tt := range []struct {
		name string
		args []string
		want int
	}{
		{"version", []string{"version"}, 0},
		{"help", []string{"help"}, 0},
		{"short help flag", []string{"-h"}, 0},
		{"long help flag", []string{"--help"}, 0},
		{"a config that loads", []string{"verify", "-config", good}, 0},
		{"a config that does not", []string{"verify", "-config", bad}, 1},
		{"a directory that is not there", []string{"verify", "-config", filepath.Join(good, "nope")}, 1},
		{"an unknown command", []string{"frobnicate"}, 2},
		{"a flag verify does not take", []string{"verify", "-nonsense"}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := run(tt.args); got != tt.want {
				t.Errorf("run(%v) = %d, want %d", tt.args, got, tt.want)
			}
		})
	}
}

// writeConfig lays out the smallest config klyft will look at: the global file
// and one view.
func writeConfig(t *testing.T, global, view string) string {
	t.Helper()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "views"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "klyft.toml"), []byte(global), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "views", "v.toml"), []byte(view), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}
