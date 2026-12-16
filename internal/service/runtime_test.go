package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The registration lock is held by a different process, as it is when a
// developer runs apply from another terminal. No HTTP or systemd is involved.
func TestRegisteredServer(t *testing.T) {
	project := os.Getenv("KLYFT_TEST_REGISTER")
	if project == "" {
		t.Skip("started by registerServer")
	}
	port, err := strconv.Atoi(os.Getenv("KLYFT_TEST_PORT"))
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan os.Signal, 1)
	signal.Notify(got, syscall.SIGHUP)
	defer signal.Stop(got)
	cleanup, err := Register(project, "127.0.0.1", port, os.Getenv("KLYFT_TEST_OVERRIDE") == "true")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	closed := make(chan struct{})
	go func() {
		if _, readErr := io.Copy(io.Discard, os.Stdin); readErr != nil {
			t.Error(readErr)
		}
		close(closed)
	}()
	fmt.Println("ready")
	for {
		select {
		case <-got:
			fmt.Println("reload")
		case <-closed:
			return
		}
	}
}

type testServer struct {
	stop  func()
	lines chan string
}

func (s testServer) expect(t *testing.T, message string) {
	t.Helper()
	select {
	case got := <-s.lines:
		if got != message {
			t.Fatalf("server wrote %q instead of %q", got, message)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %q", message)
	}
}

func registerServer(t *testing.T, root string, port int, override bool) testServer {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestRegisteredServer$")
	cmd.Env = append(os.Environ(),
		"KLYFT_TEST_REGISTER="+root,
		"KLYFT_TEST_PORT="+strconv.Itoa(port),
		"KLYFT_TEST_OVERRIDE="+strconv.FormatBool(override),
		"RUNTIME_DIRECTORY=",
		"GORACE=atexit_sleep_ms=0",
	)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 10)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	stop := func() {
		if cmd.ProcessState != nil {
			return
		}
		if err := in.Close(); err != nil {
			t.Fatal(err)
		}
		for line := range lines {
			if line == "reload" {
				t.Error("unexpected reload")
			}
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(stop)
	s := testServer{stop: stop, lines: lines}
	s.expect(t, "ready")
	return s
}

func TestReloadMatchesProjectAndRunningAddress(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	project, other := t.TempDir(), t.TempDir()
	alias := filepath.Join(t.TempDir(), "project link")
	if err := os.Symlink(project, alias); err != nil {
		t.Fatal(err)
	}
	one := registerServer(t, project, 55938, false)
	two := registerServer(t, other, 8080, true)
	if _, _, err := Reload(t.Context(), t.TempDir()); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("unrelated directory reached a server or systemctl: %v", err)
	}
	bind, port, err := Reload(t.Context(), alias)
	if err != nil || bind != "127.0.0.1" || port != 55938 {
		t.Fatalf("alias reload returned %q:%d, %v", bind, port, err)
	}
	one.expect(t, "reload")
	extra := registerServer(t, alias, 9000, false)
	if _, _, err = Reload(t.Context(), project); err == nil || !strings.Contains(err.Error(), "multiple") {
		t.Fatalf("ambiguous reload: %v", err)
	}
	extra.stop()
	one.stop()
	if _, _, err = Reload(t.Context(), project); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stopped server still available: %v", err)
	}
	if _, port, err = Reload(t.Context(), other); err != nil || port != 0 {
		t.Fatalf("did not preserve override on sibling server: %d, %v", port, err)
	}
	two.expect(t, "reload")
	two.stop()
	entries, err := os.ReadDir(userRuntime())
	if err != nil || len(entries) != 0 {
		t.Errorf("runtime records after shutdown: %v, %v", entries, err)
	}
}

func TestReloadExistingXDG(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	xdg := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	project := t.TempDir()
	s := registerServer(t, project, 55938, false)
	// Move the locked record to the location used by older releases.
	legacy := filepath.Join(xdg, "klyft")
	if err := os.Rename(userRuntime(), legacy); err != nil {
		t.Fatal(err)
	}
	if _, port, err := Reload(t.Context(), project); err != nil || port != 55938 {
		t.Fatalf("missed an existing XDG registration: %d, %v", port, err)
	}
	s.expect(t, "reload")
	if _, _, err := reloadProject(t.Context(), project, []string{legacy, legacy}, t.TempDir()); err != nil {
		t.Fatalf("duplicate paths made a single server ambiguous: %v", err)
	}
	s.expect(t, "reload")
	registerServer(t, project, 8000, false)
	if _, _, err := Reload(t.Context(), project); err == nil || !strings.Contains(err.Error(), "multiple") {
		t.Fatalf("missed ambiguity with an existing XDG registration: %v", err)
	}
}

// This file could have been left by a crashed process whose PID was reused.
// A live PID and matching project are insufficient without the owner's lock.
func TestReloadIgnoresRecycledPID(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	project := t.TempDir()
	manual := userRuntime()
	if err := os.Mkdir(manual, 0o700); err != nil {
		t.Fatal(err)
	}
	r := registration{Root: project, PID: os.Getpid(), Bind: "127.0.0.1", Port: 8080}
	payload, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(manual, recordPrefix(project)+"stale.pid"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	got := make(chan os.Signal, 1)
	signal.Notify(got, syscall.SIGHUP)
	defer signal.Stop(got)
	if _, _, err = Reload(t.Context(), project); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stale record triggered a reload: %v", err)
	}
	s := registerServer(t, project, 55938, false)
	if _, port, reloadErr := Reload(t.Context(), project); reloadErr != nil || port != 55938 {
		t.Fatalf("stale record shadowed the active server: %d, %v", port, reloadErr)
	}
	s.expect(t, "reload")
	select {
	case <-got:
		t.Fatal("delivered a signal to an unrelated process")
	default:
	}
}

func TestReloadMatchesSystemAndManualSeparately(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	project, other := t.TempDir(), t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", t.TempDir())
	system := userRuntime()
	instance := registerServer(t, project, 8080, false)
	t.Setenv("TMPDIR", t.TempDir())
	manual := userRuntime()
	local := registerServer(t, other, 8090, false)
	for _, tc := range []struct {
		dir    string
		port   int
		server testServer
	}{{project, 8080, instance}, {other, 8090, local}} {
		if _, port, err := reloadProject(t.Context(), tc.dir, []string{manual}, system); err != nil || port != tc.port {
			t.Fatalf("target %s: port %d, %v", tc.dir, port, err)
		}
		tc.server.expect(t, "reload")
	}
	registerServer(t, project, 8091, false)
	if _, _, err := reloadProject(t.Context(), project, []string{manual}, system); err == nil || !strings.Contains(err.Error(), "multiple") {
		t.Fatalf("ambiguous system and manual records: %v", err)
	}
}

func TestCleanupLeavesAnotherRegistrationAlone(t *testing.T) {
	t.Setenv("RUNTIME_DIRECTORY", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", t.TempDir())
	cleanup, err := Register(t.TempDir(), "127.0.0.1", 8080, false)
	if err != nil {
		t.Fatal(err)
	}
	dir := userRuntime()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("runtime records: %v %v", entries, err)
	}
	record := filepath.Join(dir, entries[0].Name())
	if err = os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(record, []byte("replaced"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanup()
	if _, err = os.Stat(record); err != nil {
		t.Fatalf("removed a replacement: %v", err)
	}
}

func TestReloadAcrossShells(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", t.TempDir())
	project := t.TempDir()
	fallback := registerServer(t, project, 8011, false)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if _, port, err := Reload(t.Context(), project); err != nil || port != 8011 {
		t.Errorf("login shell missed the fallback registration: %d, %v", port, err)
	} else {
		fallback.expect(t, "reload")
	}
	login := registerServer(t, project, 8012, true)
	_, _, err := Reload(t.Context(), project)
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1:8011") || !strings.Contains(err.Error(), "127.0.0.1:8012") {
		t.Errorf("expected both server addresses in ambiguity error, got %v", err)
	}
	fallback.stop()
	t.Setenv("XDG_RUNTIME_DIR", "")
	if _, port, err := Reload(t.Context(), project); err != nil || port != 0 {
		t.Errorf("non-login shell missed the override: %d, %v", port, err)
	} else {
		login.expect(t, "reload")
	}
}

func TestReloadInaccessibleService(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read inaccessible directories")
	}
	project, system := t.TempDir(), t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", t.TempDir())
	if err := os.Chmod(system, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reloadProject(t.Context(), project, []string{userRuntime()}, system); !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "klyft.service") {
		t.Errorf("missing service permission guidance: %v", err)
	}
	manual := registerServer(t, project, 8081, false)
	if _, _, err := reloadProject(t.Context(), project, []string{userRuntime()}, system); err != nil {
		t.Fatal(err)
	}
	manual.expect(t, "reload")
}
