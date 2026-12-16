// Command klyft renders a web UI from TOML configuration files.
package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ImGajeed76/klyft/internal/cli"
	"github.com/ImGajeed76/klyft/internal/starter"
)

const (
	cmdServeName     = "serve"
	cmdVerifyName    = "verify"
	cmdApplyName     = "apply"
	cmdInstallName   = "install"
	cmdUninstallName = "uninstall"
	cmdVersionName   = "version"
	cmdHelpName      = "help"
	cmdInitName      = "init"
	cmdDemoName      = "demo"
)

// version is set at build time via -ldflags.
var version = "dev"

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int { return execute(args, os.Stdout, os.Stderr) }

type console struct{ out, err *cli.Reporter }

func execute(args []string, stdout, stderr io.Writer) int {
	c := console{cli.NewReporter(stdout), cli.NewReporter(stderr)}
	opt, problem := parse(args)
	if problem != nil {
		c.err.Errorf("%s", problem.message)
		c.err.Suggest("Try", problem.hint)
		return 2
	}
	if opt.help {
		c.help(opt.name)
		return 0
	}
	switch opt.name {
	case cmdVersionName:
		c.out.Plain("klyft " + version)
		return 0
	case cmdUninstallName:
		return c.uninstall(opt)
	case cmdDemoName:
		if opt.export != "" {
			return c.exportDemo(opt.export)
		}
		if opt.apiOnly {
			return c.demoAPI(opt)
		}
		if opt.dir == "" {
			cfg, err := starter.DemoConfig()
			if err != nil {
				c.err.Errorf("Cannot start the demo: %v", err)
				return 1
			}
			return c.serve(cfg, opt)
		}
	}
	return c.project(opt)
}

func (c console) project(opt options) int {
	root, err := filepath.Abs(opt.dir)
	if err != nil {
		c.err.Errorf("Cannot resolve project directory: %v", err)
		return 1
	}
	switch opt.name {
	case cmdInitName:
		return c.initProject(root, opt.dir)
	case cmdInstallName:
		return c.install(root, opt)
	}
	cfg := c.load(root, opt)
	if cfg == nil {
		if opt.name == cmdApplyName {
			c.err.Row("", 7, "Nothing was applied. The running configuration is unchanged.")
		}
		return 1
	}
	switch opt.name {
	case cmdApplyName:
		return c.apply(cfg)
	case cmdServeName, cmdDemoName:
		return c.serve(cfg, opt)
	default:
		return 0
	}
}

func (c console) initProject(root, dir string) int {
	if err := starter.Init(root); err != nil {
		c.err.Errorf("Cannot create project: %v.", err)
		return 1
	}
	c.out.Field(projectLabel, root)
	c.out.Field("Created", "klyft.toml, views/overview.toml")
	c.out.Section("Next steps")
	c.out.Line("1. Set the API base URL in klyft.toml.")
	c.out.Line("2. Edit the request path and response fields in views/overview.toml.")
	c.out.Line("3. Verify and start your project.")
	c.out.Example(projectCommand(cmdVerifyName, dir))
	c.out.Example(projectCommand(cmdServeName, dir))
	return 0
}

func (c console) exportDemo(dir string) int {
	root, err := filepath.Abs(dir)
	if err == nil {
		err = starter.Export(root)
	}
	if err != nil {
		c.err.Errorf("Cannot export demo: %v.", err)
		return 1
	}
	c.out.Field("Exported", "Skiff configuration")
	c.out.Field(projectLabel, root)
	c.out.Command("Verify", projectCommand(cmdVerifyName, dir))
	c.out.Command("Run", projectCommand(cmdDemoName, dir))
	return 0
}

const projectLabel = "Project directory"

// Hints must be usable in a second shell, even for paths containing quotes.
func projectCommand(name, dir string) string {
	cmd := "klyft " + name
	if dir == "." && name != cmdDemoName {
		return cmd
	}
	return cmd + " " + projectArg(dir)
}

func projectArg(dir string) string {
	if strings.HasPrefix(dir, "-") {
		dir = "./" + dir
	}
	return shellArg(dir)
}

func shellArg(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-+./_") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
