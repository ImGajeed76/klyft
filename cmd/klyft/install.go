package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/service"
)

func (c console) install(root string, opt options) int {
	if !opt.dry && os.Geteuid() != 0 {
		c.err.Errorf("Installing the systemd service requires root.")
		command := "sudo klyft install --config " + shellArg(root)
		if opt.start {
			command += " --start"
		}
		c.err.Suggest("Try", command)
		return 1
	}
	if path, err := filepath.EvalSymlinks(root); err == nil {
		root = path
	}
	plan, err := service.Plan(root)
	if err != nil {
		c.err.Errorf("%v", err)
		return 1
	}
	if opt.start {
		plan.Steps = append(plan.Steps, "verify the project as the klyft service account", "systemctl enable --now klyft.service")
	}
	c.out.Field(projectLabel, root)
	if opt.dry {
		c.out.Field("Dry run", "No changes will be made.")
	} else {
		c.out.Section("Installation plan")
	}
	for _, step := range plan.Steps {
		c.out.Line("  " + step)
	}
	if !c.canInstall(root, opt) {
		return 1
	}
	if opt.dry {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err = service.Install(ctx, plan); err != nil {
		c.err.Errorf("Installation failed: %v", err)
		return 1
	}
	c.out.Field("Installed", service.UnitPath)
	return c.finishInstall(ctx, root, opt)
}

func (c console) finishInstall(ctx context.Context, root string, opt options) int {
	verify := "sudo -u klyft -g klyft " + service.BinaryPath + " verify " + shellArg(root)
	if !opt.start {
		if _, err := os.Stat(filepath.Join(root, config.GlobalFile)); err != nil {
			c.out.Line("Add your TOML files to " + root + " and make them readable by the klyft service account.")
		}
		c.out.Command("Verify", verify)
		c.out.Command("Enable and start", "sudo systemctl enable --now klyft")
		return 0
	}
	if err := service.VerifyProject(ctx, root); err != nil {
		c.err.Errorf("Installed the unit, but did not request startup. Could not %v", err)
		c.err.Row("", 7, "Give the klyft account read access to the project files and traversal access to every parent directory.")
		c.err.Command("Verify", verify)
		return 1
	}
	if err := service.Start(ctx); err != nil {
		c.err.Errorf("Installed the unit, but could not enable and start it: %v", err)
		return 1
	}
	c.out.Line("Enabled klyft at boot and requested startup.")
	return 0
}

func (c console) canInstall(root string, opt options) bool {
	if info, err := os.Stat(root); err == nil && !info.IsDir() {
		c.err.Errorf("Expected a project directory, got %s.", root)
		return false
	}
	// The generated unit uses ProtectHome and PrivateTmp. Check the same
	// constraints when previewing the plan as when installing the unit.
	for _, hidden := range []string{"/home", "/root", "/run/user", "/var/home", "/tmp", "/var/tmp"} {
		if root == hidden || strings.HasPrefix(root, hidden+"/") {
			c.err.Errorf("The service cannot access this private directory. Place klyft.toml and the project files in /etc/klyft.")
			return false
		}
	}
	if opt.start && c.load(root, opt) == nil {
		c.err.Row("", 7, "Check the project before using --start. No changes were made.")
		return false
	}
	return true
}

func (c console) uninstall(opt options) int {
	if !opt.dry && os.Geteuid() != 0 {
		c.err.Errorf("Removing the systemd service requires root.")
		preview := "klyft uninstall --dry-run"
		if opt.purge {
			preview += " --purge"
		}
		c.err.Suggest("Preview", preview)
		return 1
	}
	plan, err := service.PlanUninstall(opt.purge)
	if err != nil {
		c.err.Errorf("Cannot plan removal: %v", err)
		return 1
	}
	if opt.dry {
		c.out.Field("Dry run", "No changes will be made.")
	}
	steps := plan.Steps()
	if len(steps) == 0 {
		c.out.Line("No klyft systemd installation found. Nothing was removed.")
	} else if opt.dry {
		for _, step := range steps {
			c.out.Line("  " + step)
		}
		if !opt.purge {
			c.out.Line("To purge, include --purge when uninstalling. It cannot run afterwards.")
		}
	}
	for _, kept := range plan.Keep {
		c.out.Field("Keep", kept)
	}
	if note := plan.OwnershipNote(); note != "" {
		c.out.Warning(note)
	}
	if opt.dry || len(steps) == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err = plan.Uninstall(ctx, func(step string) { c.out.Field("Done", step) }); err != nil {
		c.err.Errorf("Uninstall stopped: %v", err)
		return 1
	}
	c.out.Line("Removed the klyft systemd installation.")
	return 0
}
