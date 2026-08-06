package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
)

// ErrNeedsRoot means the install cannot proceed without privileges.
var ErrNeedsRoot = errors.New("installing needs root")

// Install performs the plan.
//
// Every step is idempotent, so running it twice is safe and re-running after a
// partial failure finishes the job rather than compounding it.
func Install(ctx context.Context, p *InstallPlan) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("%w: re-run with sudo", ErrNeedsRoot)
	}

	if err := ensureUser(ctx); err != nil {
		return err
	}
	if err := ensureConfigDir(p.ConfigDir); err != nil {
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
		"--system", "--no-create-home", "--shell", "/usr/sbin/nologin", ServiceUser)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("creating the %s user: %w: %s", ServiceUser, err, out)
	}
	return nil
}

func ensureConfigDir(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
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

	tmp := target + ".new"
	if err := os.WriteFile(tmp, data, 0o755); err != nil { //nolint:gosec // an executable must be executable
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, target); err != nil {
		return fmt.Errorf("installing %s: %w", target, err)
	}
	return nil
}

// Start enables and starts the service.
func Start(ctx context.Context) error {
	return systemctlRun(ctx, "enable", "--now", "klyft.service")
}
