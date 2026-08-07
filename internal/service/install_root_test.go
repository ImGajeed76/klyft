package service

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// Install writes into /etc and /usr/local/bin and creates a system account, so
// it cannot run on a developer's machine. That is a reason to run it somewhere
// disposable, not a reason to leave it untested: it is the one path whose
// failure means a service that will not start, and until now every claim about
// it was made by reading.
//
// `make test-root` runs these in a container as root. They are skipped
// everywhere else, so `make check` neither needs a container nor slows down.
func requireRoot(t *testing.T) {
	t.Helper()
	if os.Getenv("KLYFT_ROOT_TESTS") != "1" {
		t.Skip("set KLYFT_ROOT_TESTS=1 and run as root; see make test-root")
	}
	if os.Geteuid() != 0 {
		t.Fatal("KLYFT_ROOT_TESTS is set but this is not root")
	}
}

// The account exists to drop privileges to, so the things that make it useless
// are a login shell and a home directory nobody asked for.
func TestEnsureUserCreatesASystemAccount(t *testing.T) {
	requireRoot(t)

	if err := ensureUser(t.Context()); err != nil {
		t.Fatalf("ensureUser: %v", err)
	}

	u, err := user.Lookup(ServiceUser)
	if err != nil {
		t.Fatalf("the %s account was not created: %v", ServiceUser, err)
	}
	if u.HomeDir == "" {
		t.Error("the account has no home directory recorded at all")
	}
	if _, err := os.Stat(u.HomeDir); err == nil {
		t.Errorf("a home directory was created at %s", u.HomeDir)
	}

	// Running it twice is what a re-run after a partial failure does.
	if err := ensureUser(t.Context()); err != nil {
		t.Errorf("ensureUser is not idempotent: %v", err)
	}
}

// The unit runs as the service account, so a config directory it cannot read is
// a service that will not start. Only root can prove this: the ownership is
// root plus the service group, which a normal user cannot set.
func TestEnsureConfigDirIsReadableByTheServiceAccount(t *testing.T) {
	requireRoot(t)

	if err := ensureUser(t.Context()); err != nil {
		t.Fatalf("ensureUser: %v", err)
	}
	gid, groupErr := serviceGroup()
	if groupErr != nil {
		t.Fatalf("serviceGroup: %v", groupErr)
	}

	dir := filepath.Join(t.TempDir(), "klyft")
	if err := ensureConfigDir(dir, 0, gid); err != nil {
		t.Fatalf("ensureConfigDir: %v", err)
	}

	info, statErr := os.Stat(dir)
	if statErr != nil {
		t.Fatalf("stat: %v", statErr)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("no unix stat")
	}
	if st.Uid != 0 {
		t.Errorf("owner uid %d, want root", st.Uid)
	}
	if int(st.Gid) != gid {
		t.Errorf("group %d, want the %s group %d", st.Gid, ServiceUser, gid)
	}
	if perm := info.Mode().Perm(); perm != configDirMode {
		t.Errorf("mode %o, want %o", perm, configDirMode)
	}
}

// Written beside the target and renamed, so a partial copy never replaces a
// running binary.
func TestInstallBinaryLandsWholeAndLeavesNoTemporary(t *testing.T) {
	requireRoot(t)

	target := filepath.Join(t.TempDir(), "klyft")
	if err := installBinary(target); err != nil {
		t.Fatalf("installBinary: %v", err)
	}

	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("nothing was installed: %v", err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("mode %o is not executable", info.Mode().Perm())
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	if src, err := os.Stat(self); err == nil && info.Size() != src.Size() {
		t.Errorf("installed %d bytes, source is %d", info.Size(), src.Size())
	}
	left, dirErr := os.ReadDir(filepath.Dir(target))
	if dirErr != nil {
		t.Fatalf("reading the target directory: %v", dirErr)
	}
	for _, e := range left {
		if e.Name() != filepath.Base(target) {
			t.Errorf("the temporary copy was left behind as %s", e.Name())
		}
	}
}

// The copy is written beside the target, and a name that can be predicted can
// be lying in wait as a symlink. Install runs as root, so following one would
// write this binary over whatever it points at.
func TestInstallBinaryDoesNotWriteThroughAPlantedLink(t *testing.T) {
	requireRoot(t)

	dir := t.TempDir()
	target := filepath.Join(dir, "klyft")

	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("untouched"), 0o600); err != nil {
		t.Fatalf("writing the victim: %v", err)
	}
	if err := os.Symlink(victim, target+".new"); err != nil {
		t.Fatalf("planting the link: %v", err)
	}

	if err := installBinary(target); err != nil {
		t.Fatalf("installBinary: %v", err)
	}

	body, err := os.ReadFile(victim)
	if err != nil {
		t.Fatalf("reading the victim: %v", err)
	}
	if string(body) != "untouched" {
		t.Errorf("the install wrote through the link: victim is now %d bytes", len(body))
	}
}

// The whole thing, against the real paths, which is the only way to know the
// steps compose. systemctl needs a running systemd, so daemon-reload is
// expected to fail in a container; everything before it must still have
// happened.
func TestInstallDoesEverythingBeforeDaemonReload(t *testing.T) {
	requireRoot(t)

	plan, planErr := Plan(ConfigDir)
	if planErr != nil {
		t.Fatalf("Plan: %v", planErr)
	}

	if err := Install(t.Context(), plan); err != nil && !strings.Contains(err.Error(), "systemctl") {
		t.Fatalf("Install failed before it reached systemctl: %v", err)
	}

	if _, err := user.Lookup(ServiceUser); err != nil {
		t.Errorf("no %s account: %v", ServiceUser, err)
	}
	if _, err := os.Stat(ConfigDir); err != nil {
		t.Errorf("no config directory: %v", err)
	}
	if _, err := os.Stat(BinaryPath); err != nil {
		t.Errorf("no binary at %s: %v", BinaryPath, err)
	}

	unit, readErr := os.ReadFile(UnitPath)
	if readErr != nil {
		t.Fatalf("no unit at %s: %v", UnitPath, readErr)
	}
	// The unit has to name the account that was actually created, or the
	// service starts as nobody and fails on its first read.
	if !strings.Contains(string(unit), "User="+ServiceUser) {
		t.Error("the installed unit does not run as the account install created")
	}
	if !strings.Contains(string(unit), "ExecStart="+BinaryPath) {
		t.Errorf("the unit does not start the binary install wrote:\n%s", unit)
	}
}

// A second install over the first is what a re-run after a partial failure
// does, and the docs promise it is safe.
func TestInstallIsIdempotent(t *testing.T) {
	requireRoot(t)

	plan, planErr := Plan(ConfigDir)
	if planErr != nil {
		t.Fatalf("Plan: %v", planErr)
	}
	for i := range 2 {
		if err := Install(t.Context(), plan); err != nil && !strings.Contains(err.Error(), "systemctl") {
			t.Fatalf("install %d failed: %v", i+1, err)
		}
	}

	u, err := user.Lookup(ServiceUser)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if _, err := strconv.Atoi(u.Uid); err != nil {
		t.Errorf("the account has a strange uid %q", u.Uid)
	}
}
