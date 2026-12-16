package service

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Root plus KLYFT_ROOT_TESTS, or skip. See the test-root target for why these
// only run in a container.
func requireRoot(t *testing.T) {
	t.Helper()
	if os.Getenv("KLYFT_ROOT_TESTS") != "1" {
		t.Skip("set KLYFT_ROOT_TESTS=1 and run as root; see make test-root")
	}
	if os.Geteuid() != 0 {
		t.Fatal("KLYFT_ROOT_TESTS is set but this is not root")
	}
}

// A home directory nobody asked for makes the drop-privileges account useless.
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
	if int(st.Gid) != gid {
		t.Errorf("group %d, want the %s group %d", st.Gid, ServiceUser, gid)
	}
	if perm := info.Mode().Perm(); perm != configDirMode {
		t.Errorf("mode %o, want %o", perm, configDirMode)
	}
}

// Nothing partial is reachable at the target, and nothing is left beside it.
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
	src, srcErr := os.Stat(self)
	if srcErr != nil {
		t.Fatalf("stat on this executable: %v", srcErr)
	}
	if info.Size() != src.Size() {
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

// The link is planted at a predictable name beside the target, which is what a
// fixed temporary name hands an attacker.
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

	installUpToSystemd(t, plan)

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
// does.
func TestInstallIsIdempotent(t *testing.T) {
	requireRoot(t)

	plan, planErr := Plan(ConfigDir)
	if planErr != nil {
		t.Fatalf("Plan: %v", planErr)
	}
	installUpToSystemd(t, plan)
	first := installedState(t)

	installUpToSystemd(t, plan)

	// Nothing moved. A second install that recreated the account would give it a
	// new uid, and one that half-wrote the binary would show as a size or a mode.
	if second := installedState(t); second != first {
		t.Errorf("the second install changed things: %+v then %+v", first, second)
	}
}

// installUpToSystemd runs an install and tolerates only the one failure a
// container cannot avoid: systemctl needs a running systemd.
func installUpToSystemd(t *testing.T, plan *InstallPlan) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if err := Install(t.Context(), plan); err == nil || !strings.Contains(err.Error(), "daemon-reload") {
		t.Fatalf("install failed before it reached systemctl: %v", err)
	}
}

// installed is what a second install must leave exactly as it found it.
type installed struct {
	uid  string
	size int64
	mode os.FileMode
}

func installedState(t *testing.T) installed {
	t.Helper()

	info, err := os.Stat(BinaryPath)
	if err != nil {
		t.Fatalf("stat %s: %v", BinaryPath, err)
	}
	u, err := user.Lookup(ServiceUser)
	if err != nil {
		t.Fatalf("lookup %s: %v", ServiceUser, err)
	}
	return installed{uid: u.Uid, size: info.Size(), mode: info.Mode().Perm()}
}

func TestMissingSystemctlStopsBeforeInstall(t *testing.T) {
	requireRoot(t)
	t.Setenv("PATH", t.TempDir())
	dir := filepath.Join(t.TempDir(), "config")
	plan, err := Plan(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = Install(t.Context(), plan); err == nil || !strings.Contains(err.Error(), "systemctl not found") {
		t.Fatalf("missing manager: %v", err)
	}
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("created project before checking systemctl: %v", err)
	}
}

// A direct file read in the verifier exercises inherited traversal permissions
// and the service group. The parent test runs as root and can read every case.
func TestVerifyAsServiceAccount(t *testing.T) {
	requireRoot(t)
	if err := ensureUser(t.Context()); err != nil {
		t.Fatal(err)
	}
	gid, err := serviceGroup()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/srv", "klyft-verify-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cleanupErr := os.RemoveAll(dir); cleanupErr != nil {
			t.Error(cleanupErr)
		}
	})
	project := filepath.Join(dir, "project")
	if err = ensureConfigDir(project, 0, gid); err != nil {
		t.Fatal(err)
	}
	script := []byte(`#!/bin/sh
test "$1" = verify && test "$2" = --config && test "$(id -un)" = klyft && cat "$3/klyft.toml"
`)
	if err = os.WriteFile(BinaryPath, script, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(project, "klyft.toml")
	if err = os.WriteFile(file, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err = VerifyProject(t.Context(), project); err == nil {
		t.Fatal("verified a root-only file")
	}
	if err = os.Chown(file, 0, gid); err != nil {
		t.Fatal(err)
	}
	if err = VerifyProject(t.Context(), project); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = VerifyProject(t.Context(), project); err == nil {
		t.Fatal("verified through a private parent")
	}
}
