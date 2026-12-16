package service

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// Like installation, this uses real system paths in the disposable root test
// container. Capture the systemd calls even though the container has no init.
func TestUninstallService(t *testing.T) {
	requireRoot(t)
	bin := t.TempDir()
	logPath := filepath.Join(bin, "calls")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("CALLS", logPath)
	stub := `#!/bin/sh
if [ "$1" = show ]; then
    [ "$FAIL_STEP" != show ] || exit 1
    echo LoadState=loaded
    echo FragmentPath=/etc/systemd/system/klyft.service
    echo "DropInPaths=$DROP_INS"
    echo "NeedDaemonReload=${DIRTY:-no}"
    exit 0
fi
echo "$*" >> "$CALLS"
if [ "$1" = "$FAIL_STEP" ]; then exit 1; fi
`
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	install := func(dir string) {
		t.Helper()
		plan, err := Plan(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err = Install(t.Context(), plan); err != nil {
			t.Fatal(err)
		}
	}
	exists := func(path string, want bool) {
		t.Helper()
		_, err := os.Lstat(path)
		if want && err != nil || !want && !os.IsNotExist(err) {
			t.Fatalf("want %s present=%v, stat returned %v", path, want, err)
		}
	}
	install(ConfigDir)
	marker := filepath.Join(ConfigDir, "klyft.toml")
	if err := os.WriteFile(marker, []byte("title='test'"), 0o640); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"DROP_INS": UnitPath + ".d/project.conf", "FAIL_STEP": "show", "DIRTY": "yes"} {
		t.Setenv(name, value)
		skip, planErr := PlanUninstall(true)
		if planErr != nil || strings.Contains(strings.Join(skip.Steps(), " "), "delete "+ConfigDir) {
			t.Fatalf("%s: cannot authorize removal: %v, %v", name, skip, planErr)
		}
		t.Setenv(name, "")
	}
	preview, err := PlanUninstall(true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(preview.Steps(), " "), "delete "+ConfigDir) {
		t.Fatal(preview.Steps())
	}
	t.Setenv("FAIL_STEP", "disable")
	if err = preview.Uninstall(t.Context(), nil); err == nil {
		t.Fatal("ignored failure to stop the unit")
	}
	for _, file := range []string{UnitPath, BinaryPath, marker} {
		exists(file, true)
	}
	t.Setenv("FAIL_STEP", "")
	remove := func(purge bool) {
		t.Helper()
		plan, planErr := PlanUninstall(purge)
		if planErr != nil {
			t.Fatal(planErr)
		}
		if uninstallErr := plan.Uninstall(t.Context(), nil); uninstallErr != nil {
			t.Fatal(uninstallErr)
		}
		exists(UnitPath, false)
		exists(BinaryPath, false)
	}
	var done []string
	record := func(step string) { done = append(done, step) }
	if err = os.WriteFile(filepath.Join(bin, "userdel"), []byte("#!/bin/sh\nexit 8\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err = preview.Uninstall(t.Context(), record); err == nil || !strings.Contains(err.Error(), "userdel") || len(done) != 1 {
		t.Fatalf("account failure: %v, completed %v", err, done)
	}
	for _, file := range []string{UnitPath, BinaryPath, marker} {
		exists(file, true)
	}
	if err = os.Remove(filepath.Join(bin, "userdel")); err != nil {
		t.Fatal(err)
	}
	remove(false)
	exists(marker, true)
	if _, err = user.Lookup(ServiceUser); err != nil {
		t.Fatal("service account missing after normal uninstall")
	}
	calls, err := os.ReadFile(logPath)
	if err != nil || string(calls) != "daemon-reload\ndisable --now klyft.service\ndisable --now klyft.service\ndisable --now klyft.service\ndaemon-reload\n" {
		t.Fatalf("systemctl: %q, %v", calls, err)
	}
	remove(false)

	custom := filepath.Join(t.TempDir(), "custom project")
	install(custom)
	customPlan, err := PlanUninstall(true)
	if err != nil || customPlan.OwnershipNote() == "" {
		t.Fatalf("no group ownership reminder: %v, %v", customPlan, err)
	}
	remove(true)
	exists(custom, true)
	exists(marker, true)
	if _, err = user.Lookup(ServiceUser); err == nil {
		t.Fatal("purge kept installer-created account")
	}

	install(ConfigDir)
	if err = os.Symlink(custom, filepath.Join(ConfigDir, "other")); err != nil {
		t.Fatal(err)
	}
	remove(true)
	exists(ConfigDir, false)
	exists(custom, true)

	install(ConfigDir)
	partial, err := PlanUninstall(false)
	if err != nil {
		t.Fatal(err)
	}
	// Inject the failure after planning, at the point where the binary is gone.
	for i, step := range partial.steps {
		if step.description == "remove "+UnitPath {
			partial.steps[i].run = func(context.Context) error { return os.ErrPermission }
		}
	}
	done = nil
	if err = partial.Uninstall(t.Context(), record); err == nil || !strings.Contains(err.Error(), "separate copy") || len(done) != 2 {
		t.Fatalf("unit failure: %v, completed %v", err, done)
	}
	exists(UnitPath, true)
	exists(BinaryPath, false)
	remove(false)
	install(ConfigDir)
	t.Setenv("FAIL_STEP", "daemon-reload")
	last, err := PlanUninstall(false)
	if err != nil {
		t.Fatal(err)
	}
	done = nil
	if err = last.Uninstall(t.Context(), record); err == nil || !strings.Contains(err.Error(), "sudo systemctl daemon-reload") || len(done) != 3 {
		t.Fatalf("reload failure: %v, completed %v", err, done)
	}
	exists(UnitPath, false)
	exists(BinaryPath, false)
	t.Setenv("FAIL_STEP", "")
	install(ConfigDir)
	remove(true)
}
