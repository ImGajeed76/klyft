package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func invoke(t *testing.T, want int, args ...string) (string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := execute(args, &out, &errOut)
	if code != want {
		t.Fatalf("%q exited %d, want %d\nstdout %s\nstderr %s", args, code, want, out.String(), errOut.String())
	}
	if strings.Contains(out.String()+errOut.String(), "\x1b") {
		t.Error("terminal styling escaped into a pipe")
	}
	return out.String(), errOut.String()
}

func TestNoArgumentsShowHelp(t *testing.T) {
	t.Chdir(t.TempDir())
	want, _ := invoke(t, 0, "--help")
	got, stderr := invoke(t, 0)
	if got != want || stderr != "" {
		t.Fatalf("bare klyft differs from --help: %q %q", got, stderr)
	}
}

func TestHelpForms(t *testing.T) {
	for _, name := range []string{"init", "demo", "serve", "verify", "apply", "version", "install", "uninstall", "help"} {
		help, other := invoke(t, 0, "help", name)
		if !strings.Contains(help, "klyft "+name) || other != "" {
			t.Errorf("missing %s help: %s %s", name, help, other)
		}
		for _, flag := range []string{"-h", "--help"} {
			out, e := invoke(t, 0, name, flag)
			if out != help || e != "" {
				t.Errorf("%s %s diverges from help", name, flag)
			}
		}
	}
	for _, flag := range []string{"-v", "--version", "version"} {
		out, e := invoke(t, 0, flag)
		if out != "klyft "+version+"\n" || e != "" {
			t.Errorf("unexpected version output %q %q", out, e)
		}
	}
}

func TestUsageStopsBeforeDoingWork(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct{ args, hint string }{
		{"--config here verify --help", "klyft verify"},
		{"verify -c here extra", "directory"},
		{"serve . more", "directory"},
		{"serve --port 0", "65535"},
		{"serve --port -1", "65535"},
		{"serve --port 70000", "65535"},
		{"verify -v", "--verbose"},
		{"verify --unknown", "verify --help"},
		{"verfiy", "klyft verify"},
		{"version extra", "version"},
		{"demo --export skiff -p 8000", "--export"},
		{"demo --api-only --export skiff", "--export"},
		{"demo --api-only ./skiff", apiOnlyFlag},
		{"demo --config ./skiff --api-only", apiOnlyFlag},
		{"demo --export skiff .", "--export"},
		{"demo --export skiff -c ./skiff", "--export"},
		{"demo --config skiff other", "directory"},
		{"init --config=", "directory"},
		{"help nope", "nope"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			out, e := invoke(t, 2, strings.Fields(tc.args)...)
			if out != "" || !strings.Contains(e, tc.hint) {
				t.Errorf("got %q %q, want %q", out, e, tc.hint)
			}
		})
	}
}

func TestProjectWorkflow(t *testing.T) {
	t.Chdir(t.TempDir())
	out, e := invoke(t, 0, "init", "my project")
	if !strings.Contains(out, "Project directory") || !strings.Contains(out, "klyft serve 'my project'") || e != "" {
		t.Fatalf("%s %s", out, e)
	}
	invoke(t, 1, "init", "my project")
	t.Chdir("my project")
	for _, args := range [][]string{{"verify"}, {"verify", "."}, {"verify", "--config", "."}, {"verify", "-c", "."}, {"verify", "-config", "."}} {
		out, e = invoke(t, 0, args...)
		if !strings.Contains(out, "2 files checked") || strings.Contains(out, "overview.toml") || e != "" {
			t.Errorf("%q: %q %q", args, out, e)
		}
	}
	for _, args := range [][]string{{"verify", ".", "--verbose"}, {"verify", "--verbose", "."}} {
		out, _ = invoke(t, 0, args...)
		if !strings.Contains(out, "views/overview.toml") {
			t.Error("missing file status")
		}
	}
	_, e = invoke(t, 1, "verify", "klyft.toml")
	if !strings.Contains(e, "klyft verify .") {
		t.Errorf("missing correction: %s", e)
	}
}

func TestBrokenFilesAreCountedOnce(t *testing.T) {
	dir := writeConfig(t, "[[sidebar]]\nview='v'\n", "[[widget]]\ntype='stat'\nlable='test'\n")
	for _, cmd := range []string{"verify", "serve", "apply"} {
		out, e := invoke(t, 1, cmd, dir)
		for _, part := range []string{dir, "views/v.toml", "2 files checked", "1 error", "Did you mean"} {
			if out != "" || !strings.Contains(e, part) {
				t.Errorf("%s wants %q, got %q %q", cmd, part, out, e)
			}
		}
		if strings.Contains(e, "does not exist") {
			t.Error("spurious missing view")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "klyft.toml"), []byte("[[sidebar]]\nview='other'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, e := invoke(t, 1, "verify", dir)
	if !strings.Contains(e, "2 errors") || !strings.Contains(e, "other") {
		t.Fatalf("independent typo hidden: %s", e)
	}
}

func TestDryRunIncludesEnablement(t *testing.T) {
	root := t.TempDir()
	for _, flag := range []string{"--start", "-and-start", "--and-start"} {
		out, e := invoke(t, 1, "install", "--config", root, "--dry-run", flag)
		if !strings.Contains(out+e, "systemctl enable --now") || !strings.Contains(e, "klyft.toml") {
			t.Errorf("%q %q", out, e)
		}
	}
	_, e := invoke(t, 1, "install", "--dry-run", "-c", "/home/alex/dashboard")
	if !strings.Contains(e, "/etc/klyft") {
		t.Error(e)
	}
	out, _ := invoke(t, 0, "install", "--dry-run", "-c", "/srv/dashboard")
	if strings.Contains(out, "enable --now") {
		t.Error("unexpected boot enablement")
	}
}

func TestExportDemo(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "example")
	invoke(t, 0, "demo", "--export", dir)
	invoke(t, 1, "demo", "--export", dir)
	out, e := invoke(t, 0, "verify", dir)
	if !strings.Contains(out, "16 files checked") || !strings.Contains(e, "preset") {
		t.Errorf("%q %q", out, e)
	}
}

func TestArgumentSuggestions(t *testing.T) {
	for _, tc := range []struct{ args, match string }{
		{"verify --loud", "--loud"},
		{"verify --config", "--config"},
		{"demo --port=65536", "65535"},
		{"serve -p -2", "65535"},
		{"serve --prot 80", "--port"},
	} {
		_, e := invoke(t, 2, strings.Fields(tc.args)...)
		if !strings.Contains(e, tc.match) {
			t.Errorf("%s: %s", tc.args, e)
		}
	}
}

func TestHelpSeparatesCommandsAndExamples(t *testing.T) {
	out, _ := invoke(t, 0, "--help")
	commands, examples, ok := strings.Cut(out, "  Examples\n")
	if !ok || !strings.Contains(commands, "  Commands\n") || !strings.Contains(examples, "    klyft demo\n    klyft init dashboard\n    klyft serve ./dashboard\n") {
		t.Fatal(out)
	}
}

func TestLogLevelHelp(t *testing.T) {
	for _, cmd := range []string{"serve", "demo"} {
		out, _ := invoke(t, 0, cmd, "--help")
		if !strings.Contains(out, "--log-level") || !strings.Contains(out, "error (default)") {
			t.Error(out)
		}
		_, msg := invoke(t, 2, cmd, "--log-level", "noisy")
		if !strings.Contains(msg, "error, warn, info, debug") {
			t.Error(msg)
		}
	}
}

func TestServerLogLevels(t *testing.T) {
	for _, tc := range []struct {
		args string
		want slog.Level
	}{
		{"demo", slog.LevelError},
		{"serve", slog.LevelError},
		{"serve --log-level error", slog.LevelError},
		{"demo --log-level=warn", slog.LevelWarn},
		{"--log-level info", slog.LevelInfo},
		{"serve --log-level DEBUG", slog.LevelDebug},
	} {
		o, problem := parse(strings.Fields(tc.args))
		if problem != nil || o.logLevel != tc.want {
			t.Errorf("%s: level %v, problem %v", tc.args, o.logLevel, problem)
		}
	}
	invoke(t, 2, "demo", "--export", "ignore", "--log-level", "info")
}

func TestUninstallOptions(t *testing.T) {
	out, _ := invoke(t, 0, "uninstall", "--help")
	for _, flag := range []string{"--dry-run", "--purge"} {
		if !strings.Contains(out, flag) {
			t.Errorf("missing %s in %s", flag, out)
		}
	}
	for _, args := range []string{"uninstall --config /srv/demo", "uninstall ./dashboard", "uninstall --start", "install --purge"} {
		if _, issue := parse(strings.Fields(args)); issue == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestDemoModes(t *testing.T) {
	for _, tc := range []struct {
		args, dir string
		apiOnly   bool
		port      int
	}{
		{"demo", "", false, 0},
		{"demo .", ".", false, 0},
		{"demo --config ./skiff", "./skiff", false, 0},
		{"demo -c ./skiff -p 8123", "./skiff", false, 8123},
		{"demo --port 8123 ./skiff", "./skiff", false, 8123},
		{"demo --api-only -p 8123", "", true, 8123},
	} {
		opt, err := parse(strings.Fields(tc.args))
		if err != nil || opt.dir != tc.dir || opt.apiOnly != tc.apiOnly || opt.port != tc.port {
			t.Errorf("%s parsed as %+v (%v)", tc.args, opt, err)
		}
	}
	out, _ := invoke(t, 0, "demo", "--help")
	if strings.Contains(out, "use the current one") || !strings.Contains(out, "demo [directory]") || !strings.Contains(out, apiOnlyFlag) {
		t.Error(out)
	}
	t.Chdir(t.TempDir())
	out, _ = invoke(t, 0, "demo", "--export", ".")
	if !strings.Contains(out, "klyft demo .") {
		t.Error(out)
	}
	_, msg := invoke(t, 1, "demo", "missing")
	if !strings.Contains(msg, "does not exist") {
		t.Error(msg)
	}
}
