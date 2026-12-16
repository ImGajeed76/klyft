package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandCorrectionsPreserveIntent(t *testing.T) {
	t.Chdir(t.TempDir())
	invoke(t, 0, "init", "my dashboard")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"help", "instal"}, "klyft install --help"},
		{[]string{"deinstall"}, "klyft --help"},
		{[]string{"help", "deinstall"}, "klyft --help"},
		{[]string{"uninstal", purgeFlag}, "klyft uninstall --help"},
		{[]string{"instal", startFlag}, "klyft install --help"},
		{[]string{"instal", dryRunFlag, "-c", "/srv/user's project"}, "klyft install --dry-run -c '/srv/user'\\''s project'"},
		{[]string{"instal", dryRunFlag, "--dry-run=false"}, "klyft install --help"},
		{[]string{"aply", "../B"}, "klyft apply ../B"},
		{[]string{"aply", "--", "-my dashboard"}, "klyft apply -- '-my dashboard'"},
		{[]string{"aply", "-c", "/srv/user's project"}, "klyft apply -c '/srv/user'\\''s project'"},
		{[]string{"aply", "A", "B"}, "klyft apply --help"},
		{[]string{"serv", "my dashboard", "-p", "8123", "--log-level", "debug"}, "klyft serve 'my dashboard' -p 8123 --log-level debug"},
		{[]string{"verify", "my dashboard", "-v"}, "klyft verify 'my dashboard' --verbose"},
		{[]string{"./my dashboard", "--port", "8000"}, "klyft serve './my dashboard' --port 8000"},
	} {
		_, stderr := invoke(t, 2, tc.args...)
		if !strings.HasSuffix(stderr, "Try      "+tc.want+"\n") {
			t.Errorf("%q: want %q, got %s", tc.args, tc.want, stderr)
		}
	}
}

func TestMisplacedOptions(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{dryRunFlag, "install"}, "klyft install --dry-run"},
		{[]string{dryRunFlag, "uninstall", purgeFlag}, "klyft uninstall --dry-run --purge"},
		{[]string{startFlag, "install"}, "klyft install --help"},
		{[]string{"--verbose", "verify", "my project"}, "klyft verify --verbose 'my project'"},
		{[]string{"--export", "verify", "demo"}, "klyft demo --export verify"},
		{[]string{"--config", "serve", "verify", "--verbose"}, "klyft verify --config serve --verbose"},
	} {
		_, stderr := invoke(t, 2, tc.args...)
		if !strings.Contains(stderr, "Put the command before its options.") || !strings.Contains(stderr, tc.want+"\n") {
			t.Errorf("%q: want %q, got %s", tc.args, tc.want, stderr)
		}
	}
	if o, issue := parse([]string{"--config", "verify"}); issue != nil || o.dir != "verify" || o.name != cmdServeName {
		t.Errorf("misread option value as command: %v, %v", o, issue)
	}
}

func TestProjectFileCorrection(t *testing.T) {
	t.Chdir(t.TempDir())
	invoke(t, 0, "init", "--", "-my project")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"verify", "--verbose", "--", "-my project/klyft.toml"}, "klyft verify './-my project' --verbose"},
		{[]string{"serve", "./-my project/klyft.toml", "--port", "8090", "--log-level", "INFO"}, "klyft serve './-my project' --port 8090 --log-level info"},
	} {
		_, stderr := invoke(t, 1, tc.args...)
		if !strings.Contains(stderr, tc.want) {
			t.Errorf("%q: want %q, got %s", tc.args, tc.want, stderr)
		}
	}
}

func TestMissingProjectAdvice(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("empty", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ command, dir, want string }{
		{"apply", "empty", "klyft apply"},
		{"apply", "missing", "does not exist"},
		{"verify", "missing", "does not exist"},
		{"serve", "missing", "does not exist"},
		{"verify", "missing/klyft.toml", "does not exist"},
	} {
		_, stderr := invoke(t, 1, tc.command, tc.dir)
		if strings.Contains(stderr, "klyft init") || strings.Contains(stderr, "klyft demo") || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s %s: %s", tc.command, tc.dir, stderr)
		}
	}
	_, stderr := invoke(t, 1, "verify", "empty")
	if !strings.Contains(stderr, "klyft init empty") {
		t.Error(stderr)
	}
	_, stderr = invoke(t, 1, "serve", "--port", "8123", "empty", "--log-level", "WARN")
	if !strings.Contains(stderr, "klyft demo --port 8123 --log-level warn") {
		t.Error(stderr)
	}
}

func TestProjectAdviceRespectsStarterConflicts(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, path := range []string{"cargo/Cargo.toml", "nested/team/views/page.txt"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		dir, _, _ := strings.Cut(path, "/")
		_, stderr := invoke(t, 1, "verify", dir)
		if strings.Contains(stderr, "klyft init") || !strings.Contains(stderr, "klyft.toml") {
			t.Error(stderr)
		}
		_, stderr = invoke(t, 1, "init", dir)
		if !strings.Contains(stderr, "already exists") || !strings.Contains(stderr, "new project directory") {
			t.Error(stderr)
		}
	}
	if err := os.Symlink("cargo", "link"); err != nil {
		t.Fatal(err)
	}
	_, stderr := invoke(t, 1, "init", "link")
	if strings.Contains(stderr, "klyft init") || !strings.Contains(stderr, "symbolic link") {
		t.Error(stderr)
	}
}

func TestCheckedFilesExcludeIgnoredEntries(t *testing.T) {
	root := writeConfig(t, "[[sidebar]]\nview='v'\n", "title='hello'\n")
	if err := os.WriteFile(filepath.Join(root, "views", "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, stderr := invoke(t, 0, "verify", root, "--verbose")
	if strings.Contains(out, "notes.txt") || !strings.Contains(out, "2 files checked") || !strings.Contains(stderr, "notes.txt") {
		t.Errorf("stdout %s stderr %s", out, stderr)
	}
	if err := os.Mkdir(filepath.Join(root, "views", "archive.toml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "views", "bad.toml"), []byte("title = ["), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr = invoke(t, 1, "verify", "--verbose", root)
	if strings.Count(stderr, "archive.toml") != 1 || strings.Count(stderr, "notes.txt") != 1 || !strings.Contains(stderr, "3 files checked") {
		t.Error(stderr)
	}
}
