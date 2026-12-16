package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ErrNotRunning means no live registration matches the selected project.
var ErrNotRunning = errors.New("no running klyft found")

// ErrMultipleServers means apply cannot identify one reload target.
var ErrMultipleServers = errors.New("multiple servers use this project")

// A directory can be served by several processes. Use separate records so
// that a second start cannot replace the first instance or remove it on exit.
type registration struct {
	Root         string
	PID          int
	Bind         string
	Port         int
	PortOverride bool
}

func projectPath(root string) (string, error) {
	path, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

func recordPrefix(root string) string {
	return fmt.Sprintf("%x-", sha256.Sum256([]byte(root)))
}

// A custom XDG_RUNTIME_DIR is unknowable to another shell. Publish in
// one of the two conventional locations and always search both.
func standardRuntime() string {
	return filepath.Join("/run/user", strconv.Itoa(os.Geteuid()), "klyft")
}

func fallbackRuntime() string {
	return filepath.Join(os.TempDir(), "klyft-"+strconv.Itoa(os.Geteuid()))
}

func userRuntime() string {
	if filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "klyft") == standardRuntime() {
		return standardRuntime()
	}
	return fallbackRuntime()
}

func manualRuntimes() []string {
	dirs := []string{fallbackRuntime(), standardRuntime()}
	// Include registrations from older servers in the current shell's XDG directory.
	if dir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) {
		if path := filepath.Join(dir, "klyft"); path != standardRuntime() {
			dirs = append(dirs, path)
		}
	}
	return dirs
}

// A per-user directory under the shared temporary directory must be private
// and owned by the caller. Apply checks the same conditions as serve.
func checkPrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode().Perm()&0o077 != 0 || int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("%s must be a private directory owned by the current user", dir)
	}
	return nil
}

// Register publishes a listening server. Call cleanup when it stops. systemd
// provides RUNTIME_DIRECTORY for the unit with RuntimeDirectory=klyft.
func Register(root, bind string, port int, portOverride bool) (func(), error) {
	project, err := projectPath(root)
	if err != nil {
		return nil, err
	}
	dir := userRuntime()
	if os.Getenv("RUNTIME_DIRECTORY") == RuntimeDir {
		dir = RuntimeDir
	} else {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		if err := checkPrivateDir(dir); err != nil {
			return nil, err
		}
	}
	r := registration{Root: project, PID: os.Getpid(), Bind: bind, Port: port, PortOverride: portOverride}
	return r.publish(dir)
}

func (r registration) publish(dir string) (func(), error) {
	// A reader must never see a partially written record.
	file, err := os.CreateTemp(dir, recordPrefix(r.Root)+strconv.Itoa(r.PID)+"-*")
	if err != nil {
		return nil, err
	}
	path := file.Name()
	cleanup := func() {
		own, ownErr := file.Stat()
		current, statErr := os.Lstat(path)
		if ownErr == nil && statErr == nil && os.SameFile(own, current) {
			//nolint:errcheck,gosec // unlocking on close also invalidates records left behind after a crash
			os.Remove(path)
		}
		//nolint:errcheck,gosec // the record is no longer needed on shutdown
		file.Close()
	}
	err = r.write(file, dir == RuntimeDir)
	dest := path + ".pid"
	if err == nil {
		err = os.Rename(path, dest)
	}
	if err != nil {
		cleanup()
		return nil, err
	}
	path = dest
	return cleanup, nil
}

func (r registration) write(file *os.File, system bool) error {
	// An advisory lock follows the lifetime of this process. Its owner can
	// be queried later even when the executable has been renamed or replaced.
	lock := syscall.Flock_t{Type: syscall.F_WRLCK}
	if err := syscall.FcntlFlock(file.Fd(), syscall.F_SETLK, &lock); err != nil {
		return err
	}
	if system {
		if err := file.Chmod(0o640); err != nil {
			return err
		}
	}
	return json.NewEncoder(file).Encode(r)
}

type runningServer struct {
	registration
	process *os.Process
	unit    bool
}

func (r registration) address() string {
	return net.JoinHostPort(r.Bind, strconv.Itoa(r.Port))
}

func (s *runningServer) release() {
	//nolint:errcheck,gosec // the process handle is no longer needed
	s.process.Release()
}

// RunningAddress looks up another process serving this project without signalling it.
func RunningAddress(root string) (string, error) {
	project, err := projectPath(root)
	if err != nil {
		return "", err
	}
	target, err := findServer(project, manualRuntimes(), RuntimeDir)
	if err != nil {
		return "", err
	}
	defer target.release()
	return target.address(), nil
}

// Reload signals the only running instance of this project and returns its
// active address. A zero port means a CLI override supersedes server.port.
func Reload(ctx context.Context, root string) (bind string, port int, err error) {
	project, err := projectPath(root)
	if err != nil {
		return "", 0, err
	}
	return reloadProject(ctx, project, manualRuntimes(), RuntimeDir)
}

func reloadProject(ctx context.Context, project string, manual []string, system string) (string, int, error) {
	target, err := findServer(project, manual, system)
	if err != nil {
		return "", 0, err
	}
	defer target.release()
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if err := target.process.Signal(syscall.SIGHUP); err != nil {
		if !target.unit || !errors.Is(err, os.ErrPermission) {
			return "", 0, fmt.Errorf("requesting reload: %w", err)
		}
		if err := systemctlRun(ctx, "reload", "klyft.service"); err != nil {
			return "", 0, err
		}
	}
	if target.PortOverride {
		target.Port = 0
	}
	return target.Bind, target.Port, nil
}

func findServer(project string, manual []string, system string) (selected *runningServer, err error) {
	var first *runningServer
	defer func() {
		if first != nil && selected == nil {
			first.release()
		}
	}()
	for _, dir := range append(manual, system) {
		unit := dir == system
		matches, listErr := records(dir, project, unit)
		if unit && errors.Is(listErr, os.ErrPermission) && first != nil {
			// A private systemd runtime should not disable a user's own server.
			continue
		}
		if listErr != nil {
			return nil, registrationError(listErr, unit)
		}
		for _, file := range matches {
			r, process, readErr := liveRecord(file, project)
			if readErr != nil {
				return nil, registrationError(readErr, unit)
			}
			if process == nil {
				continue
			}
			server := &runningServer{registration: r, process: process, unit: unit}
			if first == nil {
				first = server
				continue
			}
			server.release()
			// Two paths to the same registration are still one instance.
			if first.PID != r.PID {
				return nil, fmt.Errorf("%w at %s (PID %d) and %s (PID %d). Stop the extra instance and try again", ErrMultipleServers, first.address(), first.PID, r.address(), r.PID)
			}
		}
	}
	if first == nil {
		return nil, ErrNotRunning
	}
	return first, nil
}

func registrationError(err error, unit bool) error {
	if unit && errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("cannot check klyft.service (%w). For the installed service, run apply as a user who can read its registration", err)
	}
	return err
}

func records(dir, project string, system bool) ([]string, error) {
	if !system {
		if err := checkPrivateDir(dir); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			return nil, err
		}
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prefix := recordPrefix(project)
	// Startup checks for other instances after registering. Opening and
	// closing our own record here would drop this process's fcntl lock.
	own := prefix + strconv.Itoa(os.Getpid()) + "-"
	var paths []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), own) {
			continue
		}
		if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), prefix) && strings.HasSuffix(entry.Name(), ".pid") {
			paths = append(paths, filepath.Join(dir, entry.Name()))
		}
	}
	return paths, nil
}

func liveRecord(path, project string) (registration, *os.Process, error) {
	var r registration
	file, err := os.Open(path) //nolint:gosec // regular entries of the private runtime directory or systemd runtime only
	if errors.Is(err, os.ErrNotExist) {
		return r, nil, nil
	}
	if err != nil {
		return r, nil, err
	}
	//nolint:errcheck // read-only handle
	defer file.Close()
	if err = json.NewDecoder(file).Decode(&r); err != nil {
		return r, nil, fmt.Errorf("reading registration %s: %w", path, err)
	}
	if r.Root != project || r.PID <= 0 {
		return r, nil, errors.New("server registration does not match the project")
	}
	// Acquire the process handle before checking lock ownership. A record
	// left behind by a crash cannot authorize signalling a recycled PID.
	process, err := os.FindProcess(r.PID)
	if err != nil {
		return r, nil, err
	}
	lock := syscall.Flock_t{Type: syscall.F_RDLCK}
	err = syscall.FcntlFlock(file.Fd(), syscall.F_GETLK, &lock)
	if err != nil || lock.Type != syscall.F_WRLCK || int(lock.Pid) != r.PID {
		//nolint:errcheck,gosec // not a live owner
		process.Release()
		return r, nil, err
	}
	return r, process, nil
}
