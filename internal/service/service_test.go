package service

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The unit is the one file klyft writes outside its own directory, it runs as
// root to install, and nobody reads it again until something is wrong. Its
// hardening is the whole reason a self-hoster should be willing to run this.
func TestUnitIsHardened(t *testing.T) {
	unit := Unit("/usr/local/bin/klyft", "/etc/klyft")

	// Each of these is a way a compromised klyft could reach past its job.
	// klyft reads config and talks to one HTTP upstream; nothing here should
	// ever need relaxing, so a missing line is a regression rather than a
	// preference.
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

// ExecReload and klyft apply must do the same thing. Two reload paths that
// behave differently is how someone ends up convinced a config change did not
// take, and apply's own path signals SIGHUP.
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

// PIDFiles is what lets klyft apply reload a server started by a normal user
// without going through systemctl, which on a desktop means a polkit password
// prompt to reload your own process.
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

// A klyft that cannot write a pid file still serves; it just cannot be reloaded
// by that route. So this must never fail loudly, and must report which path it
// actually used.
func TestWritePIDFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)

	path := WritePIDFile()
	// The system path is tried first and is unwritable in a test, so the user
	// one is what should come back.
	want := filepath.Join(dir, "klyft.pid")
	if path != want {
		t.Fatalf("WritePIDFile() = %q, want %q", path, want)
	}

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the pid file: %v", err)
	}
	if got := string(body); got != strconv.Itoa(os.Getpid()) {
		t.Errorf("pid file holds %q, want this process id", got)
	}
}
