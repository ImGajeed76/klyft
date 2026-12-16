package service

import (
	"context"
	"flag"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// An edited service can still be removed even when its project is uncertain.
// Only an unambiguous installer-style command can make a project eligible for purge.
func serviceCommand(unit string) (args string, single bool) {
	var inService bool
	count := 0
	for line := range strings.SplitSeq(unit, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inService = line == "[Service]"
		}
		key, value, ok := strings.Cut(line, "=")
		if !inService || !ok || strings.TrimSpace(key) != "ExecStart" {
			continue
		}
		count++
		rest, matches := strings.CutPrefix(strings.TrimSpace(value), BinaryPath+" serve ")
		if matches {
			args = rest
		} else {
			args = ""
		}
	}
	return args, count == 1
}

func projectFromArgs(args string, single bool) string {
	if !single || args == "" {
		return ""
	}
	// The installer quotes paths containing whitespace as a single final word.
	for _, prefix := range []string{"--config ", "-config "} {
		if quoted, found := strings.CutPrefix(args, prefix); found && strings.HasPrefix(quoted, `"`) {
			value, err := strconv.Unquote(quoted)
			if err != nil {
				return ""
			}
			return value
		}
	}
	// Accept ordinary options in either order. Unknown syntax never grants
	// permission to remove a directory.
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var project string
	for _, name := range []string{"config", "c"} {
		fs.Func(name, "", func(value string) error {
			if project != "" || value == "" {
				return flag.ErrHelp
			}
			project = value
			return nil
		})
	}
	fs.String("log-level", "", "")
	fs.Int("port", 0, "")
	fs.Int("p", 0, "")
	words := strings.Fields(args)
	if fs.Parse(words) != nil || fs.NArg() != 0 {
		return ""
	}
	return project
}

// systemd can run a different project from the one named in the file. Ask
// the manager about overrides and pending edits instead of guessing which
// drop-in directories are relevant on this machine.
func defaultProjectLoaded() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "show", "--all", "--property=LoadState,FragmentPath,DropInPaths,NeedDaemonReload", "klyft.service").Output()
	if err != nil {
		return false
	}
	props := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		if name, value, ok := strings.Cut(line, "="); ok {
			props[name] = value
		}
	}
	drops, known := props["DropInPaths"]
	return known && drops == "" && props["LoadState"] == "loaded" && props["FragmentPath"] == UnitPath && props["NeedDaemonReload"] == "no"
}
