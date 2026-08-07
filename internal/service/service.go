// Package service installs and signals klyft's systemd unit.
//
// Installing is separated from running so `klyft install` can be a one-shot
// command that leaves a machine able to start klyft on boot, and `klyft apply`
// can reach a running instance without knowing how it was started.
package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Paths klyft installs to. Conventional locations rather than configurable
// ones: an installer that puts files somewhere unusual is an installer nobody
// can undo by hand.
const (
	UnitPath    = "/etc/systemd/system/klyft.service"
	BinaryPath  = "/usr/local/bin/klyft"
	ConfigDir   = "/etc/klyft"
	RuntimeDir  = "/run/klyft"
	PIDFile     = RuntimeDir + "/klyft.pid"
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
ExecStart=%[2]s serve -config %[3]s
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
ReadOnlyPaths=%[3]s

[Install]
WantedBy=multi-user.target
`

// Unit renders the systemd unit for a binary and config directory.
func Unit(binary, configDir string) string {
	return fmt.Sprintf(unitTemplate, ServiceUser, binary, configDir)
}

// ErrNotRunning means no klyft process could be found to signal.
var ErrNotRunning = errors.New("no running klyft found")

// Reload asks a running klyft to re-read its config.
//
// The pid file first: signalling a process we own needs no authority. systemctl
// is the fallback, because acting on a system unit as a non-root user goes
// through polkit, which on a desktop means a password prompt.
func Reload(ctx context.Context) error {
	if err := reloadViaPIDFile(); err == nil {
		return nil
	}
	return systemctlRun(ctx, "reload", "klyft.service")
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
		return fmt.Errorf("systemctl %s: %w: %s",
			strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// PIDFiles are the places klyft may have recorded its process id, in order.
//
// The system location is where systemd's RuntimeDirectory puts it. The user one
// exists because klyft is run by hand constantly while a config is being
// written, and that is exactly when someone reloads most; requiring root to
// reload a klyft you started yourself would make apply useless in development.
func PIDFiles() []string {
	paths := []string{PIDFile}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		paths = append(paths, filepath.Join(dir, "klyft.pid"))
	}
	return paths
}

// WritePIDFile records this process id somewhere Reload can find it.
//
// Failure is not fatal and not reported: a klyft that cannot write a pid file
// still serves perfectly well, it just cannot be reloaded by that route.
func WritePIDFile() string {
	for _, path := range PIDFiles() {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			continue
		}
		pid := strconv.Itoa(os.Getpid())
		if err := os.WriteFile(path, []byte(pid), 0o644); err == nil { //nolint:gosec // a pid is not a secret
			return path
		}
	}
	return ""
}

func reloadViaPIDFile() error {
	var data []byte
	var readErr error

	for _, path := range PIDFiles() {
		data, readErr = os.ReadFile(path) //nolint:gosec // paths are fixed, not caller-supplied
		if readErr == nil {
			break
		}
	}
	if readErr != nil {
		return fmt.Errorf("%w: no pid file in %s",
			ErrNotRunning, strings.Join(PIDFiles(), " or "))
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return fmt.Errorf("pid file %s does not contain a pid: %w", PIDFile, err)
	}

	if !processIsKlyft(pid) {
		return fmt.Errorf("%w: pid %d is not klyft", ErrNotRunning, pid)
	}

	proc, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("%w: pid %d", ErrNotRunning, pid)
	}
	if err := proc.Signal(syscall.SIGHUP); err != nil {
		return fmt.Errorf("%w: signalling pid %d: %w", ErrNotRunning, pid, err)
	}
	return nil
}

// processIsKlyft reports whether a pid belongs to a klyft.
//
// A pid file outlives its writer and pids get reused, so SIGHUP could land on
// an unrelated process. Unconfirmed counts as no: refusing costs a fallback to
// systemctl, signalling the wrong process costs whatever it was doing.
func processIsKlyft(pid int) bool {
	comm, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	if err != nil {
		return false
	}
	// comm holds the executable name, truncated to 15 characters.
	return strings.TrimSpace(string(comm)) == filepath.Base(BinaryPath)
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
