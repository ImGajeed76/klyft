package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/ImGajeed76/klyft/internal/cli"
	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/service"
	"github.com/ImGajeed76/klyft/internal/starter"
)

func (c console) load(root string, o options) *config.Config {
	if !c.checkDirectory(root, o) {
		return nil
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	cfg, ds, err := config.LoadAndValidate(root)
	if err != nil {
		c.err.Errorf("%v", err)
		return nil
	}
	if ds.HasErrors() {
		c.err.Field(projectLabel, root)
		report(c.err, cfg, ds, o.verbose)
		return nil
	}
	if len(ds) > 0 {
		c.err.Field(projectLabel, root)
		c.err.Diagnostics(ds)
	}
	if o.name == cmdVerifyName {
		if o.verbose && len(ds) == 0 {
			c.out.Field(projectLabel, root)
		}
		report(c.out, cfg, ds, o.verbose)
	}
	return cfg
}

func report(r *cli.Reporter, cfg *config.Config, ds config.Diagnostics, verbose bool) {
	if verbose {
		type tally struct{ errs, warns int }
		files := make(map[string]tally)
		for _, d := range ds {
			t := files[d.File]
			if d.Severity == config.SeverityError {
				t.errs++
			} else {
				t.warns++
			}
			files[d.File] = t
		}

		names := slices.Clone(cfg.CheckedFiles)
		slices.Sort(names[1:]) // Keep klyft.toml first.
		r.Blank()
		for _, file := range names {
			f := files[file]
			r.FileStatus(file, f.errs, f.warns)
		}
		r.Blank()
	}
	if ds.HasErrors() {
		r.Diagnostics(ds)
	}
	r.Summary(cfg.Root, len(cfg.CheckedFiles), ds)
}

func (c console) apply(cfg *config.Config) int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bind, port, err := service.Reload(ctx, cfg.Root)
	if errors.Is(err, service.ErrNotRunning) {
		c.err.Errorf("No running server for %s.", cfg.Root)
		c.err.Suggest("Try", projectCommand(cmdServeName, cfg.Root))
		return 1
	}
	if err != nil {
		c.err.Errorf("Cannot reload %s: %v", cfg.Root, err)
		return 1
	}
	c.out.Line("Reload requested for " + cfg.Root)
	if bind != cfg.Global.BindOrDefault() || port != 0 && port != cfg.Global.PortOrDefault() {
		c.out.Row("Note", 7, "Restart klyft to use the new listening address.")
	} else if c.out.Interactive() {
		c.out.Line("Refresh the page after the server reloads.")
	}
	return 0
}

func (c console) checkDirectory(root string, o options) bool {
	info, err := os.Stat(root)
	switch {
	case errors.Is(err, os.ErrNotExist):
		c.err.Errorf("Directory %s does not exist.", root)
		c.projectHint(o)
		return false
	case err != nil:
		c.err.Errorf("Cannot read project: %v", err)
		return false
	case !info.IsDir():
		c.err.Errorf("Expected a project directory, got %s.", root)
		if filepath.Base(root) == config.GlobalFile && o.name != cmdInstallName {
			cmd := "klyft " + o.name + " " + projectArg(filepath.Dir(o.dir))
			if o.verbose {
				cmd += " " + verboseFlag
			}
			c.err.Suggest("Try", cmd+o.serverFlags(o.port))
		}
		return false
	}

	_, err = os.Stat(filepath.Join(root, config.GlobalFile))
	if err == nil {
		return true
	}
	if !errors.Is(err, os.ErrNotExist) {
		c.err.Errorf("Cannot read project: %v", err)
		return false
	}
	c.err.Errorf("No klyft.toml found in %s.", root)
	if (o.name == cmdServeName || o.name == cmdVerifyName) && starter.CanInit(root) {
		c.err.Suggest("Try", projectCommand(cmdInitName, o.dir))
		c.err.Suggest("Or", "klyft demo"+o.serverFlags(o.port))
	} else {
		c.projectHint(o)
	}
	return false
}

func (c console) projectHint(o options) {
	switch o.name {
	case cmdApplyName:
		c.err.Row("", 7, "Run "+cli.Syntax("klyft apply")+" in the running project's directory or pass the directory containing its klyft.toml.")
	case cmdDemoName:
		c.err.Row("", 7, "Choose an exported Skiff directory or run klyft demo for the bundled example.")
	case cmdServeName, cmdVerifyName:
		c.err.Row("", 7, "Check the path and select a directory containing klyft.toml.")
	}
}
