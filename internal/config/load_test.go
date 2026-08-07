package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeConfig materialises a config tree from a path-to-contents map and returns
// its root. Paths use forward slashes and may nest.
func writeConfig(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()

	for p, contents := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", p, err)
		}
		if err := os.WriteFile(full, []byte(contents), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	return root
}

// summaries flattens diagnostics to their summary text, for matching.
func summaries(ds Diagnostics) []string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.Summary)
	}
	return out
}

// hasSummaryContaining reports whether any diagnostic mentions want.
func hasSummaryContaining(ds Diagnostics, want string) bool {
	for _, d := range ds {
		if strings.Contains(d.Summary, want) {
			return true
		}
	}
	return false
}

const minimalGlobal = `
title = "Test"

[server]
port = 55938

[api]
base_url = "https://example.test/api"
`

func TestLoadReadsAllFourKinds(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"requests/list-nodes.toml": `
[send]
method = "GET"
path = "/nodes"

[output]
nodes = "{{ map(response.data, .node) }}"
`,
		"forms/basics.toml": `
[[element]]
name = "name"
type = "text"
label = "Name"
`,
		"klyfts/create.toml": `
title = "Create"

[[step]]
title = "Basics"
form = "basics"
`,
		"views/guests.toml": `
title = "Guests"

[[widget]]
type = "stat"
span = 4
`,
	})

	cfg, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %v", summaries(diags))
	}

	if len(cfg.Request) != 1 || cfg.Request["list-nodes"] == nil {
		t.Errorf("requests: got %v", cfg.Request)
	}
	if len(cfg.Form) != 1 || cfg.Form["basics"] == nil {
		t.Errorf("forms: got %v", cfg.Form)
	}
	if len(cfg.Klyft) != 1 || cfg.Klyft["create"] == nil {
		t.Errorf("klyfts: got %v", cfg.Klyft)
	}
	if len(cfg.View) != 1 || cfg.View["guests"] == nil {
		t.Errorf("views: got %v", cfg.View)
	}

	if got := cfg.Global.TitleOrDefault(); got != "Test" {
		t.Errorf("title: got %q", got)
	}
	if got := cfg.Global.PortOrDefault(); got != 55938 {
		t.Errorf("port: got %d", got)
	}
	// Debug binds its own port so a debug instance is never mistaken for real.
	if cfg.Global.DebugPortOrDefault() == cfg.Global.PortOrDefault() {
		t.Error("debug port must differ from the main port")
	}
}

// TestLoadIDIsBasenameNotPath is the property that makes "organise however you
// like" true: a file can move between subdirectories without breaking
// references to it.
func TestLoadIDIsBasenameNotPath(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"klyft.toml":                          minimalGlobal,
		"requests/vm/lifecycle/clone.toml":    "[send]\nmethod = \"POST\"\npath = \"/clone\"\n",
		"requests/shallow.toml":               "[send]\npath = \"/shallow\"\n",
		"forms/deeply/nested/here/form1.toml": "[[element]]\nname = \"a\"\ntype = \"text\"\n",
	})

	cfg, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %v", summaries(diags))
	}

	if cfg.Request["clone"] == nil {
		t.Errorf("nested request should be addressable as \"clone\", got %v", cfg.Request)
	}
	if cfg.Request["shallow"] == nil {
		t.Errorf("missing \"shallow\", got %v", cfg.Request)
	}
	if cfg.Form["form1"] == nil {
		t.Errorf("deeply nested form should be addressable as \"form1\", got %v", cfg.Form)
	}
	// The file path is still recorded, because diagnostics need to point at it.
	if got := cfg.Request["clone"].File; got != "requests/vm/lifecycle/clone.toml" {
		t.Errorf("File: got %q", got)
	}
}

// TestLoadRejectsDuplicateBasename is the cost of basename ids, so the error has
// to name both files or it is useless.
func TestLoadRejectsDuplicateBasename(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"klyft.toml":                minimalGlobal,
		"requests/vm/clone.toml":    "[send]\npath = \"/a\"\n",
		"requests/lxc/clone.toml":   "[send]\npath = \"/b\"\n",
		"requests/keep-me-too.toml": "[send]\npath = \"/c\"\n",
	})

	_, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !diags.HasErrors() {
		t.Fatal("want a duplicate-id error, got none")
	}

	var dup *Diagnostic
	for i := range diags {
		if strings.Contains(diags[i].Summary, "duplicate id") {
			dup = &diags[i]
		}
	}
	if dup == nil {
		t.Fatalf("no duplicate-id diagnostic in %v", summaries(diags))
	}
	if !strings.Contains(dup.Detail, "requests/lxc/clone.toml") {
		t.Errorf("detail should name the file that claimed the id first, got %q", dup.Detail)
	}
	if !strings.Contains(dup.File, "requests/vm/clone.toml") {
		t.Errorf("diagnostic should be located at the colliding file, got %q", dup.File)
	}
}

// TestLoadRejectsUnknownTopLevelDir catches the typo that would otherwise load
// nothing while reporting the config as valid.
func TestLoadRejectsUnknownTopLevelDir(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"klyft.toml":            minimalGlobal,
		"request/oops.toml":     "[send]\npath = \"/a\"\n",
		"requests/correct.toml": "[send]\npath = \"/b\"\n",
	})

	_, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !hasSummaryContaining(diags, "not a recognised config directory") {
		t.Fatalf("want an unknown-directory error, got %v", summaries(diags))
	}

	// A rejection without a fix is only half an error message.
	var hinted bool
	for _, d := range diags {
		if strings.Contains(d.Summary, "not a recognised") && strings.Contains(d.Hint, "requests") {
			hinted = true
		}
	}
	if !hinted {
		t.Error("want a hint suggesting \"requests\"")
	}
}

func TestLoadRequiresGlobalFile(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"requests/a.toml": "[send]\npath = \"/a\"\n",
	})

	_, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !hasSummaryContaining(diags, "klyft.toml is missing") {
		t.Fatalf("want a missing-global error, got %v", summaries(diags))
	}
}

// TestLoadRejectsUnknownKey covers the worst failure mode a config language has:
// a mistyped key that reads as valid while its field keeps the zero value.
func TestLoadRejectsUnknownKey(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"views/v.toml": `
title = "V"
refres = "10s"
`,
	})

	_, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !hasSummaryContaining(diags, "unknown key") {
		t.Fatalf("want an unknown-key error, got %v", summaries(diags))
	}

	var hinted bool
	for _, d := range diags {
		if strings.Contains(d.Summary, "unknown key") && strings.Contains(d.Hint, "refresh") {
			hinted = true
		}
	}
	if !hinted {
		t.Errorf("want a hint suggesting \"refresh\", got %+v", diags)
	}
}

func TestLoadReportsParseErrorWithLine(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"views/broken.toml": `
title = "V"
this is not toml
`,
	})

	_, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !diags.HasErrors() {
		t.Fatal("want a parse error, got none")
	}

	var located bool
	for _, d := range diags {
		if d.File == "views/broken.toml" && d.Line > 0 {
			located = true
		}
	}
	if !located {
		t.Errorf("a parse error must carry a line number, got %+v", diags)
	}
}

// TestLoadRecoversBlockOrder is the end-to-end version of what order_test.go
// pins in isolation: interleaving has to survive real file loading.
func TestLoadRecoversBlockOrder(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"klyft.toml": minimalGlobal,
		"forms/f.toml": `
[[element]]
name = "name"
type = "text"

[[request]]
use = "list-nodes"

[[element]]
name = "node"
type = "select"

[[request]]
use = "list-templates"
`,
	})

	cfg, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %v", summaries(diags))
	}

	form := cfg.Form["f"]
	if form == nil {
		t.Fatal("form not loaded")
	}

	want := []BlockRef{
		{Kind: BlockElement, Index: 0},
		{Kind: BlockRequest, Index: 0},
		{Kind: BlockElement, Index: 1},
		{Kind: BlockRequest, Index: 1},
	}
	if len(form.Blocks) != len(want) {
		t.Fatalf("blocks: got %v, want %v", form.Blocks, want)
	}
	for i := range want {
		if form.Blocks[i] != want[i] {
			t.Fatalf("blocks: got %v, want %v", form.Blocks, want)
		}
	}
}

func TestLoadWarnsOnNonTOMLFile(t *testing.T) {
	root := writeConfig(t, map[string]string{
		"klyft.toml":            minimalGlobal,
		"requests/notes.md":     "not config",
		"requests/genuine.toml": "[send]\npath = \"/a\"\n",
	})

	_, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diags.HasErrors() {
		t.Fatalf("a stray file should warn, not fail: %v", summaries(diags))
	}
	if _, warns := diags.Counts(); warns == 0 {
		t.Errorf("want a warning about the ignored file, got %v", summaries(diags))
	}
}

func TestLoadMissingDirectoryIsNotAnError(t *testing.T) {
	// A config need not use every kind.
	root := writeConfig(t, map[string]string{
		"klyft.toml":      minimalGlobal,
		"views/only.toml": "title = \"Only\"\n",
	})

	cfg, diags, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %v", summaries(diags))
	}
	if len(cfg.Request) != 0 || len(cfg.Form) != 0 || len(cfg.Klyft) != 0 {
		t.Error("absent directories should simply yield nothing")
	}
}

func TestLoadFailsOnMissingRoot(t *testing.T) {
	cfg, diags, err := Load(filepath.Join(t.TempDir(), "does-not-exist"))
	if err == nil {
		t.Fatal("want an error for a missing config directory")
	}
	if cfg != nil || diags != nil {
		t.Error("a directory that cannot be opened yields nothing to report on")
	}
}

// klyft carries the operator's upstream credentials and authenticates nobody,
// so reaching the port is reaching the API. Listening wider than the machine it
// runs on is a decision, and it belongs in the file.
func TestBindDefaultsToLoopback(t *testing.T) {
	cfg := loadForBind(t, minimalGlobal)
	if got := cfg.Global.BindOrDefault(); got != DefaultBind {
		t.Errorf("bind = %q, want %q", got, DefaultBind)
	}
	if DefaultBind != "127.0.0.1" {
		t.Errorf("DefaultBind = %q, which is not loopback", DefaultBind)
	}
}

func TestBindIsConfigurable(t *testing.T) {
	cfg := loadForBind(t, strings.Replace(minimalGlobal,
		"port = 55938", "port = 55938\nbind = \"0.0.0.0\"", 1))
	if got := cfg.Global.BindOrDefault(); got != "0.0.0.0" {
		t.Errorf("bind = %q, want the configured one", got)
	}
}

func loadForBind(t *testing.T, global string) *Config {
	t.Helper()
	cfg, diags, err := Load(writeConfig(t, map[string]string{"klyft.toml": global}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %v", summaries(diags))
	}
	return cfg
}

// The rebinding guard keys off this, so it has to decide on the address rather
// than on how the address was spelled. "::1" and "localhost" are loopback, and
// treating them as wide switches the guard off on an instance that is not
// reachable from anywhere else.
func TestBindsBeyondLoopbackDecidesOnTheAddress(t *testing.T) {
	for bind, want := range map[string]bool{
		"":            false,
		"127.0.0.1":   false,
		"127.0.0.2":   false,
		"::1":         false,
		"[::1]":       false,
		"localhost":   false,
		"Localhost":   false,
		"LOCALHOST":   false,
		"0.0.0.0":     true,
		"::":          true,
		"192.168.1.5": true,
	} {
		global := minimalGlobal
		if bind != "" {
			global = strings.Replace(global, "port = 55938",
				"port = 55938\nbind = \""+bind+"\"", 1)
		}
		if got := loadForBind(t, global).Global.BindsBeyondLoopback(); got != want {
			t.Errorf("bind %q: got %v, want %v", bind, got, want)
		}
	}
}
