package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strings"
)

// RemovalPlan describes the installed service. The same operations drive the
// preview and actual removal, and none takes a path from the command line.
type RemovalPlan struct {
	steps      []removal
	Keep       []string
	accountGID string
}

type removal struct {
	description string
	recovery    string
	run         func(context.Context) error
}

// Steps returns the operations in execution order.
func (p *RemovalPlan) Steps() []string {
	names := make([]string, len(p.steps))
	for i, step := range p.steps {
		names[i] = step.description
	}
	return names
}

// PlanUninstall inspects the fixed systemd installation. A standalone copy of
// klyft on PATH does not by itself indicate a service installation.
func PlanUninstall(purge bool) (*RemovalPlan, error) {
	info, err := os.Lstat(UnitPath)
	if errors.Is(err, os.ErrNotExist) {
		return noUnitPlan(purge), nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular unit file at %s", UnitPath)
	}
	data, err := os.ReadFile(UnitPath)
	if err != nil {
		return nil, err
	}
	args, single := serviceCommand(string(data))
	if args == "" {
		return nil, fmt.Errorf("%s does not look like a klyft installation", UnitPath)
	}
	project := projectFromArgs(args, single)
	plan := &RemovalPlan{steps: []removal{
		{description: "systemctl disable --now klyft.service", run: func(ctx context.Context) error {
			return systemctlRun(ctx, "disable", "--now", "klyft.service")
		}},
	}}
	if purge {
		if err = plan.planPurge(project); err != nil {
			return nil, err
		}
	} else {
		if project == "" {
			project = "project directory"
		}
		plan.Keep = append(plan.Keep, project+" and account "+ServiceUser)
	}
	// Keep the unit as evidence of this installation until file removal succeeds.
	if binary, statErr := os.Lstat(BinaryPath); statErr == nil {
		if !binary.Mode().IsRegular() {
			return nil, fmt.Errorf("expected a regular executable at %s, check the path before removing the service", BinaryPath)
		}
		binaryStep := removeFile(BinaryPath)
		if self, selfErr := os.Executable(); selfErr == nil && self == BinaryPath {
			binaryStep.description += " (the command you are running)"
		}
		plan.steps = append(plan.steps, binaryStep)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return nil, statErr
	}
	unitStep := removeFile(UnitPath)
	unitStep.recovery = "Retry uninstall from a separate copy of klyft."
	plan.steps = append(plan.steps, unitStep, removal{description: "systemctl daemon-reload", recovery: "The unit is gone. Run sudo systemctl daemon-reload to finish.", run: func(ctx context.Context) error {
		return systemctlRun(ctx, "daemon-reload")
	}})
	return plan, nil
}

func noUnitPlan(purge bool) *RemovalPlan {
	plan := &RemovalPlan{}
	if purge {
		if _, statErr := os.Lstat(ConfigDir); statErr == nil {
			plan.Keep = append(plan.Keep, ConfigDir+" (no installed unit)")
		}
		if _, lookupErr := user.Lookup(ServiceUser); lookupErr == nil {
			plan.Keep = append(plan.Keep, "account "+ServiceUser+" (no installed unit)")
		}
	}
	return plan
}

func removeFile(path string) removal {
	return removal{description: "remove " + path, run: func(context.Context) error {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}}
}

func (p *RemovalPlan) planPurge(project string) error {
	// Only the installer default is eligible. Never derive a deletion path from
	// the contents of the unit, including when a custom project is under /etc/klyft.
	// Account removal can fail while processes still use it. Leave the
	// project intact on that failure, with the unit still available for retry.
	if err := p.planAccountRemoval(); err != nil {
		return err
	}
	switch {
	case project == "" || project == ConfigDir && !defaultProjectLoaded():
		p.Keep = append(p.Keep, ConfigDir+" (cannot confirm the active project, check systemd overrides)")
	case project != ConfigDir:
		p.Keep = append(p.Keep, "custom project directory "+project)
	default:
		return p.planDefaultRemoval()
	}
	return nil
}

func (p *RemovalPlan) planAccountRemoval() error {
	account, err := user.Lookup(ServiceUser)
	var unknown user.UnknownUserError
	if errors.As(err, &unknown) {
		return nil
	}
	if err != nil {
		return err
	}
	if account.Uid == "0" || account.Name != accountMarker {
		p.Keep = append(p.Keep, "existing account "+ServiceUser+" (ownership unverified)")
		return nil
	}
	p.accountGID = account.Gid
	p.steps = append(p.steps, removal{description: "remove system user " + ServiceUser, run: removeAccount})
	return nil
}

func (p *RemovalPlan) planDefaultRemoval() error {
	info, err := os.Lstat(ConfigDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		p.Keep = append(p.Keep, ConfigDir+" (not a regular directory)")
		return nil
	}
	// RemoveAll leaves symlink targets alone but descends into bind mounts.
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return fmt.Errorf("checking mounts before purge: %w", err)
	}
	if containsConfigMount(string(mounts)) {
		p.Keep = append(p.Keep, ConfigDir+" (contains a mount)")
		return nil
	}
	p.steps = append(p.steps, removal{description: "delete " + ConfigDir + " and all its contents", run: func(context.Context) error {
		return os.RemoveAll(ConfigDir)
	}})
	return nil
}

func containsConfigMount(mounts string) bool {
	for line := range strings.SplitSeq(mounts, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 && (fields[4] == ConfigDir || strings.HasPrefix(fields[4], ConfigDir+"/")) {
			return true
		}
	}
	return false
}

func removeAccount(ctx context.Context) error {
	// Leave home directories alone, including when an operator changed the path.
	out, err := exec.CommandContext(ctx, "userdel", ServiceUser).CombinedOutput()
	if err != nil {
		if detail := strings.TrimSpace(string(out)); detail != "" {
			return fmt.Errorf("userdel: %w: %s", err, detail)
		}
		return fmt.Errorf("userdel: %w", err)
	}
	return nil
}

// OwnershipNote flags retained files that may outlive the system group.
func (p *RemovalPlan) OwnershipNote() string {
	if p.accountGID == "" || len(p.Keep) == 0 {
		return ""
	}
	return "Check group ownership on the retained files. Removing klyft may leave them assigned to numeric group " + p.accountGID + "."
}

// Uninstall stops at the first failed operation. In particular, a failed stop
// must leave the files and account available to the running service.
func (p *RemovalPlan) Uninstall(ctx context.Context, completed func(string)) error {
	if os.Geteuid() != 0 {
		return ErrNeedsRoot
	}
	if p.accountGID != "" {
		if _, err := exec.LookPath("userdel"); err != nil {
			return fmt.Errorf("cannot remove the installer-created account: %w", err)
		}
	}
	for _, step := range p.steps {
		if err := step.run(ctx); err != nil {
			if step.recovery == "" {
				step.recovery = "Correct the error and retry the same command."
			}
			return fmt.Errorf("%w. %s", err, step.recovery)
		}
		if completed != nil {
			completed(step.description)
		}
	}
	return nil
}
