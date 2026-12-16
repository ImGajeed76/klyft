package service

import (
	"context"
	"fmt"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

// VerifyProject runs the installed verifier with the unit's user and group.
// A root-only read cannot establish that the service can traverse every
// parent or open every file in a project.
func VerifyProject(ctx context.Context, project string) error {
	u, err := user.Lookup(ServiceUser)
	if err != nil {
		return err
	}
	group, err := user.LookupGroup(ServiceUser)
	if err != nil {
		return err
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil || uid == 0 {
		return fmt.Errorf("invalid service user ID %q", u.Uid)
	}
	gid, err := strconv.ParseUint(group.Gid, 10, 32)
	if err != nil {
		return err
	}
	ids, err := u.GroupIds()
	if err != nil {
		return err
	}
	creds := &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	for _, id := range ids {
		n, parseErr := strconv.ParseUint(id, 10, 32)
		if parseErr != nil {
			return parseErr
		}
		creds.Groups = append(creds.Groups, uint32(n))
	}
	cmd := exec.CommandContext(ctx, BinaryPath, "verify", "--config", project) //nolint:gosec // fixed executable, project is a single argument
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: creds}
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return fmt.Errorf("verify as %s: %w\n%s", ServiceUser, runErr, strings.TrimSpace(string(out)))
	}
	return nil
}
