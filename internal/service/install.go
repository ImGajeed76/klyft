package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
)

// ErrNeedsRoot means changing the system service requires privileges.
var ErrNeedsRoot = errors.New("managing the system service requires root")

// configDirMode lets the service traverse and read the directory, and nothing
// else write it.
const configDirMode = 0o750

// A reused account belongs to its administrator. Only accounts created by
// this installer get a marker that uninstall --purge can recognize.
const accountMarker = "klyft service account (created by klyft install)"

// Install performs the plan.
//
// Every step is idempotent, so running it twice is safe and re-running after a
// partial failure finishes the job rather than compounding it.
func Install(ctx context.Context, p *InstallPlan) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("%w: re-run with sudo", ErrNeedsRoot)
	}

	if _, err := exec.LookPath("systemctl"); err != nil {
		return fmt.Errorf("systemctl not found, installation requires systemd: %w", err)
	}
	if err := ensureUser(ctx); err != nil {
		return err
	}
	gid, err := serviceGroup()
	if err != nil {
		return err
	}
	if err := ensureConfigDir(p.ConfigDir, 0, gid); err != nil {
		return err
	}
	if err := installBinary(p.Binary); err != nil {
		return err
	}
	if err := os.WriteFile(UnitPath, []byte(p.Unit), 0o644); err != nil { //nolint:gosec // a systemd unit is world-readable by design
		return fmt.Errorf("writing %s: %w", UnitPath, err)
	}
	return systemctlRun(ctx, "daemon-reload")
}

// ensureUser creates the service account if it is missing.
//
// A system account with no login shell and no home: klyft needs an identity to
// drop privileges to, not a user anyone signs in as.
func ensureUser(ctx context.Context) error {
	if _, err := user.Lookup(ServiceUser); err == nil {
		return nil
	}

	useradd, err := exec.LookPath("useradd")
	if err != nil {
		return fmt.Errorf("useradd not found, so the %s user cannot be created: %w", ServiceUser, err)
	}

	//nolint:gosec // useradd is resolved from PATH and every argument is a fixed literal
	cmd := exec.CommandContext(ctx, useradd,
		"--system", "--no-create-home", "--shell", "/usr/sbin/nologin", "--comment", accountMarker, ServiceUser)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("creating the %s user: %w: %s", ServiceUser, err, out)
	}
	return nil
}

// serviceGroup is the group id the service account runs under.
func serviceGroup() (int, error) {
	u, err := user.Lookup(ServiceUser)
	if err != nil {
		return 0, fmt.Errorf("looking up the %s user: %w", ServiceUser, err)
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return 0, fmt.Errorf("the %s user has group %q: %w", ServiceUser, u.Gid, err)
	}
	return gid, nil
}

// ensureConfigDir creates the config directory the service can read.
//
// root owns it and the service group reads it: klyft reads its config, never
// writes it. An existing directory is left alone; its permissions are the
// operator's arrangement.
func ensureConfigDir(dir string, uid, gid int) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, configDirMode); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	// Chmod as well, because MkdirAll subtracts the umask from the mode.
	if err := os.Chmod(dir, configDirMode); err != nil {
		return fmt.Errorf("setting permissions on %s: %w", dir, err)
	}
	if err := os.Chown(dir, uid, gid); err != nil {
		return fmt.Errorf("giving %s to the %s group: %w", dir, ServiceUser, err)
	}
	return nil
}

// installBinary copies this executable into place, unless it is already there.
//
// Written beside the target and renamed, because a partial copy over a running
// binary is how a service comes back broken. Rename within a directory is
// atomic.
func installBinary(target string) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("finding this binary: %w", err)
	}
	if self == target {
		return nil
	}

	data, err := os.ReadFile(self) //nolint:gosec // the path is this process's own executable
	if err != nil {
		return fmt.Errorf("reading this binary: %w", err)
	}

	// A fresh name rather than target + ".new". A fixed one can be lying in wait
	// as a symlink, and a plain write follows it, so an install running as root
	// would put this binary wherever that link points.
	tmp, err := os.CreateTemp(filepath.Dir(target), ".klyft-install-")
	if err != nil {
		return fmt.Errorf("writing beside %s: %w", target, err)
	}
	name := tmp.Name()
	installed := false
	defer func() {
		if installed {
			return
		}
		//nolint:errcheck,gosec // the install has already failed and said why; a
		// leftover copy is not the thing to report instead
		os.Remove(name)
	}()

	if err := writeExecutable(tmp, data); err != nil {
		return fmt.Errorf("writing %s: %w", name, err)
	}
	if err := os.Rename(name, target); err != nil {
		return fmt.Errorf("installing %s: %w", target, err)
	}
	installed = true
	return nil
}

// writeExecutable fills a new file and closes it, reporting a close failure
// when nothing earlier went wrong. On some filesystems that is where a failed
// write is finally reported.
func writeExecutable(f *os.File, data []byte) (err error) {
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()

	if _, err = f.Write(data); err != nil {
		return err
	}
	return f.Chmod(0o755)
}

// Start enables and starts the service.
func Start(ctx context.Context) error {
	return systemctlRun(ctx, "enable", "--now", "klyft.service")
}
