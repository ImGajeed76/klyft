// Package service installs and signals klyft's systemd unit.
//
// Installing is separated from running so `klyft install` can be a one-shot
// command that leaves a machine able to start klyft on boot, and `klyft apply`
// can reach a running instance without knowing how it was started.
package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Paths klyft installs to. Conventional locations rather than configurable
// ones: an installer that puts files somewhere unusual is an installer nobody
// can undo by hand.
const (
	UnitPath    = "/etc/systemd/system/klyft.service"
	BinaryPath  = "/usr/local/bin/klyft"
	ConfigDir   = "/etc/klyft"
	RuntimeDir  = "/run/klyft"
	ServiceUser = "klyft"
)

// unitTemplate is the systemd unit klyft installs.
//
// ExecReload is wired to SIGHUP so `klyft apply` and `systemctl reload klyft`
// do the same thing. Two ways to reload that behave differently is how someone
// ends up convinced a config change did not take.
const unitTemplate = `[Unit]
Description=klyft
Documentation=https://github.com/ImGajeed76/klyft
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=%[1]s
Group=%[1]s
ExecStart=%[2]s serve --config %[3]s
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
RestartSec=5s

RuntimeDirectory=klyft
RuntimeDirectoryMode=0750

# klyft reads config and talks to an upstream. It has no business writing
# anywhere, loading kernel modules, or gaining privileges.
NoNewPrivileges=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectSystem=strict
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
RestrictNamespaces=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
ReadOnlyPaths=%[4]s

[Install]
WantedBy=multi-user.target
`

// Unit renders the systemd unit for a binary and config directory.
func Unit(binary, configDir string) string {
	path := unitPath(configDir)
	// Only ExecStart expands environment variables.
	return fmt.Sprintf(unitTemplate, ServiceUser, unitPath(binary), strings.ReplaceAll(path, "$", "$$"), path)
}

// Both directives parse systemd specifiers and whitespace-separated words.
func unitPath(path string) string {
	path = strings.ReplaceAll(path, "%", "%%")
	if strings.ContainsAny(path, " \t\n\r\"'\\") {
		return strconv.Quote(path)
	}
	return path
}

// systemctlRun invokes systemctl with fixed arguments.
//
// One place, because every call has the same shape and the same two failure
// modes: systemctl missing, or the unit refusing.
func systemctlRun(ctx context.Context, args ...string) error {
	systemctl, err := exec.LookPath("systemctl")
	if err != nil {
		return fmt.Errorf("systemctl not found: %w", err)
	}

	//nolint:gosec // systemctl is resolved from PATH and every argument is a fixed literal
	cmd := exec.CommandContext(ctx, systemctl, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		command := "systemctl " + strings.Join(args, " ")
		if detail := strings.TrimSpace(string(out)); detail != "" {
			return fmt.Errorf("%s: %w: %s", command, err, detail)
		}
		return fmt.Errorf("%s: %w", command, err)
	}
	return nil
}

// InstallPlan is what an install would do, so it can be shown before it is
// done and so a dry run is the same code path as the real one.
type InstallPlan struct {
	Binary    string
	ConfigDir string
	Unit      string

	// Steps are human-readable, in the order they will happen.
	Steps []string
}

// Plan works out what installing would involve.
func Plan(configDir string) (*InstallPlan, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("finding this binary: %w", err)
	}
	self, err = filepath.Abs(self)
	if err != nil {
		return nil, fmt.Errorf("resolving this binary: %w", err)
	}

	p := &InstallPlan{
		Binary:    BinaryPath,
		ConfigDir: configDir,
		Unit:      Unit(BinaryPath, configDir),
	}

	// Install's own order: the account first, because the config directory is
	// created owned by its group. A plan that lists them differently is a plan
	// nobody can check against what happens.
	p.Steps = append(p.Steps,
		"create the system user "+ServiceUser,
		"create "+configDir+" if it does not exist",
	)
	if self != BinaryPath {
		p.Steps = append(p.Steps, "copy "+self+" to "+BinaryPath)
	}
	p.Steps = append(p.Steps,
		"write "+UnitPath,
		"systemctl daemon-reload",
	)
	return p, nil
}
