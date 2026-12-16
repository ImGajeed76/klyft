package service

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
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

	if !strings.Contains(unit, "ExecStart=/opt/klyft/bin/klyft serve --config /srv/klyft-config") {
		t.Errorf("ExecStart is wrong:\n%s", unit)
	}
	if !strings.Contains(unit, "ReadOnlyPaths=/srv/klyft-config") {
		t.Error("ReadOnlyPaths did not follow the config directory")
	}
	if strings.Contains(unit, "%!") {
		t.Errorf("the unit template has a formatting error:\n%s", unit)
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
	if !strings.Contains(p.Unit, "--config /srv/klyft-config") {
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

func TestUnitKeepsDirectoryAsOneArgument(t *testing.T) {
	unit := Unit(BinaryPath, "/srv/My project 100%")
	for _, want := range []string{`serve --config "/srv/My project 100%%"`, `ReadOnlyPaths="/srv/My project 100%%"`} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %q", want)
		}
	}
}

func TestContainsConfigMount(t *testing.T) {
	for _, tc := range []struct {
		mount string
		want  bool
	}{
		{"/etc", false}, {ConfigDir, true}, {"/etc/klyft/forms", true}, {"/etc/klyft-backup", false},
	} {
		if got := containsConfigMount("42 1 0:20 / " + tc.mount + " rw - tmpfs tmpfs rw\n"); got != tc.want {
			t.Errorf("mount %s: got %v", tc.mount, got)
		}
	}
}

func installedProject(unit string) string {
	return projectFromArgs(serviceCommand(unit))
}

func TestInstalledProjectUsesOnlyLaunchDirectory(t *testing.T) {
	unit := Unit(BinaryPath, ConfigDir)
	if got := installedProject(strings.Replace(unit, "--config", "-config", 1)); got != ConfigDir {
		t.Fatalf("legacy project %q", got)
	}
	custom := ConfigDir + "/team"
	if got := installedProject("# klyft serve --config /etc/klyft\n" + Unit(BinaryPath, custom)); got != custom {
		t.Errorf("got %q, want %q", got, custom)
	}
	if got := installedProject("ExecStart=/usr/bin/other serve --config /etc/klyft"); got != "" {
		t.Errorf("unrelated unit matched %q", got)
	}
}

func TestUnitProjectWithOptions(t *testing.T) {
	const start = "serve --config /etc/klyft"
	for _, args := range []string{"serve --log-level info --config /etc/klyft", "serve -config /etc/klyft --log-level debug", "serve --config /etc/klyft --port 55939"} {
		unit := strings.Replace(Unit(BinaryPath, ConfigDir), start, args, 1)
		if got := installedProject(unit); got != ConfigDir {
			t.Errorf("command %s selected %q", args, got)
		}
	}
	for _, extra := range []string{"\n[Service]\nExecStart=\nExecStart=" + BinaryPath + " serve --config /etc/klyft/team", "\n[Service]\nExecStart = /usr/bin/other"} {
		if installedProject(Unit(BinaryPath, ConfigDir)+extra) == ConfigDir {
			t.Error("conflicting launch directives authorized default removal")
		}
	}
}
