package service

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestUnitIsHardened(t *testing.T) {
	unit := Unit("/usr/local/bin/klyft", "/etc/klyft")

	// Asserted one by one so a dropped line is a regression rather than a
	// preference someone relaxed on purpose.
	for _, directive := range []string{
		"NoNewPrivileges=yes",
		"ProtectSystem=strict",
		"ProtectHome=yes",
		"ProtectKernelModules=yes",
		"PrivateDevices=yes",
		"RestrictNamespaces=yes",
		"MemoryDenyWriteExecute=yes",
		"RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX",
	} {
		if !strings.Contains(unit, directive) {
			t.Errorf("unit has dropped %q", directive)
		}
	}

	// Running as root would make every hardening line above decorative.
	if strings.Contains(unit, "User=root") {
		t.Error("unit runs as root")
	}
	if !strings.Contains(unit, "User="+ServiceUser) {
		t.Errorf("unit does not run as %s", ServiceUser)
	}

	// The config directory is the one path klyft needs, and it needs it
	// read-only. Anything else is a bug in the unit, not in klyft.
	if !strings.Contains(unit, "ReadOnlyPaths=/etc/klyft") {
		t.Error("the config directory is not mounted read-only")
	}
}

func TestUnitReloadsWithSIGHUP(t *testing.T) {
	unit := Unit("/usr/local/bin/klyft", "/etc/klyft")
	if !strings.Contains(unit, "ExecReload=/bin/kill -HUP $MAINPID") {
		t.Error("ExecReload does not send SIGHUP, so systemctl reload and klyft apply would diverge")
	}
}

func TestUnitPlacesItsArguments(t *testing.T) {
	unit := Unit("/opt/klyft/bin/klyft", "/srv/klyft-config")

	if !strings.Contains(unit, "ExecStart=/opt/klyft/bin/klyft serve -config /srv/klyft-config") {
		t.Errorf("ExecStart is wrong:\n%s", unit)
	}
	// %[3]s appears twice, so a positional slip shows up here rather than as a
	// service that starts and serves the wrong directory.
	if !strings.Contains(unit, "ReadOnlyPaths=/srv/klyft-config") {
		t.Error("ReadOnlyPaths did not follow the config directory")
	}
	if strings.Contains(unit, "%!") {
		t.Errorf("the unit template has a formatting error:\n%s", unit)
	}
}

func TestPIDFilesPrefersTheSystemPath(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")

	paths := PIDFiles()
	if len(paths) != 2 {
		t.Fatalf("got %v, want the system path and the user one", paths)
	}
	if paths[0] != PIDFile {
		t.Errorf("first path = %q, want the system one %q", paths[0], PIDFile)
	}
	if paths[1] != "/run/user/1000/klyft.pid" {
		t.Errorf("second path = %q", paths[1])
	}
}

func TestPIDFilesWithoutARuntimeDir(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")

	if paths := PIDFiles(); len(paths) != 1 || paths[0] != PIDFile {
		t.Errorf("got %v, want only the system path", paths)
	}
}

func TestWritePIDFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)

	// Which of the two comes back depends on privilege: the system path is
	// tried first and root can write it, so assert the contract rather than the
	// outcome of running unprivileged.
	path := WritePIDFile()
	if !slices.Contains(PIDFiles(), path) {
		t.Fatalf("WritePIDFile() = %q, which Reload does not look in: %v", path, PIDFiles())
	}

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the pid file: %v", err)
	}
	if got := string(body); got != strconv.Itoa(os.Getpid()) {
		t.Errorf("pid file holds %q, want this process id", got)
	}
}

func TestReloadRefusesAPIDThatIsNotKlyft(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)

	// A live process that is not klyft: the shape of a recycled pid.
	pid := os.Getpid()
	path := filepath.Join(dir, "klyft.pid")
	if err := os.WriteFile(path, []byte(strconv.Itoa(pid)), 0o600); err != nil {
		t.Fatalf("writing the pid file: %v", err)
	}

	// Caught so that a regression reports a failure instead of killing the run.
	got := make(chan os.Signal, 1)
	signal.Notify(got, syscall.SIGHUP)
	defer signal.Stop(got)

	err := reloadViaPIDFile()
	if err == nil {
		t.Error("reload signalled a process that is not klyft")
	} else if !errors.Is(err, ErrNotRunning) {
		t.Errorf("error = %v, want one wrapping ErrNotRunning", err)
	}

	select {
	case <-got:
		t.Error("SIGHUP was delivered to a process that is not klyft")
	case <-time.After(50 * time.Millisecond):
	}
}

// The guard must also accept a real klyft, or apply never works. A symlink named
// klyft is enough: the kernel fills comm from the path it executed.
func TestReloadSignalsARealKlyft(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep on this machine")
	}
	dir := t.TempDir()
	impostor := filepath.Join(dir, filepath.Base(BinaryPath))
	if err := os.Symlink(sleep, impostor); err != nil {
		t.Fatalf("linking: %v", err)
	}

	cmd := exec.CommandContext(t.Context(), impostor, "30")
	// CommandContext kills the process when the test's context is cancelled.
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting: %v", err)
	}

	if !processIsKlyft(cmd.Process.Pid) {
		t.Fatalf("pid %d, running %s, was not recognised as klyft", cmd.Process.Pid, impostor)
	}

	t.Setenv("XDG_RUNTIME_DIR", dir)
	// Every path Reload looks in, not only the user one. As root the system path
	// is writable too, so another test can leave one there and reloadViaPIDFile
	// reads that first.
	for _, path := range PIDFiles() {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			continue
		}
		if err := os.WriteFile(path, []byte(strconv.Itoa(cmd.Process.Pid)), 0o644); err != nil {
			continue
		}
	}
	if err := reloadViaPIDFile(); err != nil {
		t.Errorf("reload refused a real klyft: %v", err)
	}
}

func TestEnsureConfigDirIsReadableByTheService(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "klyft")

	if err := ensureConfigDir(dir, os.Getuid(), os.Getgid()); err != nil {
		t.Fatalf("ensureConfigDir: %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o750 {
		t.Errorf("mode = %o, want 750", perm)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("no unix stat on this platform")
	}
	if int(st.Gid) != os.Getgid() {
		t.Errorf("group = %d, want %d, so the service cannot read it", st.Gid, os.Getgid())
	}
}

func TestEnsureConfigDirLeavesAnExistingOneAlone(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	if err := ensureConfigDir(dir, os.Getuid(), os.Getgid()); err != nil {
		t.Fatalf("ensureConfigDir: %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("mode = %o, want the 700 it already had", perm)
	}
}

func TestPlanDescribesTheInstall(t *testing.T) {
	p, err := Plan("/srv/klyft-config")
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}

	if p.ConfigDir != "/srv/klyft-config" {
		t.Errorf("ConfigDir = %q", p.ConfigDir)
	}
	if p.Binary != BinaryPath {
		t.Errorf("Binary = %q, want %q", p.Binary, BinaryPath)
	}
	// The unit has to serve the config dir the plan was made for.
	if !strings.Contains(p.Unit, "-config /srv/klyft-config") {
		t.Errorf("the planned unit does not serve the planned config:\n%s", p.Unit)
	}

	// The test binary is not the install target, so the copy is part of the plan.
	joined := strings.Join(p.Steps, "\n")
	for _, want := range []string{
		"to " + BinaryPath,
		"create the system user " + ServiceUser,
		"write " + UnitPath,
		"systemctl daemon-reload",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the plan does not mention %q:\n%s", want, joined)
		}
	}
}
