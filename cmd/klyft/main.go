// Command klyft renders a web UI from TOML configuration files.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ImGajeed76/klyft/internal/cli"
	"github.com/ImGajeed76/klyft/internal/config"
)

// DefaultConfigDir is where klyft looks when nothing says otherwise.
const DefaultConfigDir = "/etc/klyft"

func main() {
	os.Exit(run(os.Args[1:]))
}

// run returns the process exit code, so main stays a single line and everything
// below is testable without exiting the test binary.
func run(args []string) int {
	if len(args) == 0 {
		return cmdServe(nil)
	}

	command, rest := args[0], args[1:]
	switch command {
	case "verify":
		return cmdVerify(rest)
	case "apply":
		return cmdApply(rest)
	case "install":
		return cmdInstall(rest)
	case "debug":
		return cmdDebug(rest)
	case "version":
		return cmdVersion()
	case "help", "-h", "--help":
		usage()
		return 0
	default:
		if strings.HasPrefix(command, "-") {
			// No subcommand, just flags: serve.
			return cmdServe(args)
		}
		r := cli.NewStdoutReporter()
		r.Errorf("unknown command %q", command)
		usage()
		return 2
	}
}

func usage() {
	r := cli.NewStdoutReporter()
	r.Banner()
	r.Line("klyft renders a web UI from TOML configuration files.")
	r.Blank()
	r.Line("  klyft                 run the server")
	r.Line("  klyft verify          check the config and report problems")
	r.Line("  klyft apply           check, then reload the running server")
	r.Line("  klyft install         install the systemd service")
	r.Line("  klyft debug           run with the grid overlay, no writes")
	r.Line("  klyft version         print the version")
	r.Blank()
	r.Line("  -config <dir>         config directory (default " + DefaultConfigDir + ")")
	r.Blank()
}

// configFlags builds a flag set carrying the options every command shares.
func configFlags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	dir := fs.String("config", DefaultConfigDir, "config directory")
	return fs, dir
}

// cmdVerify loads the config and reports what is wrong with it, without
// starting anything.
func cmdVerify(args []string) int {
	fs, dir := configFlags("verify")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	r := cli.NewStdoutReporter()
	root := resolveDir(*dir)
	r.Header("verify", root)

	cfg, diags, err := config.Load(root)
	if err != nil {
		r.Errorf("%v", err)
		return 1
	}

	// Validation only runs on what parsed. A file that failed to load is not in
	// cfg, so checking references into it would produce a second, confusing
	// error about something the reader already knows is broken.
	diags = append(diags, config.Validate(cfg)...)

	seen := reportPerFile(r, cfg, diags)
	r.Diagnostics(diags)
	r.Summary(seen, diags)

	if diags.HasErrors() {
		return 1
	}
	return 0
}

// reportPerFile prints the summary table, one row per config file, so a reader
// sees the shape of their config before they see its problems. It returns how
// many rows it printed.
//
// The table covers files that loaded and files that only produced problems. A
// file that failed to parse never reaches cfg, and leaving it out of the table
// would suggest klyft never looked at it.
func reportPerFile(r *cli.Reporter, cfg *config.Config, diags config.Diagnostics) int {
	type tally struct{ errs, warns int }

	byFile := make(map[string]tally)
	for _, d := range diags {
		if d.File == "" {
			continue
		}
		t := byFile[d.File]
		if d.Severity == config.SeverityError {
			t.errs++
		} else {
			t.warns++
		}
		byFile[d.File] = t
	}

	rows := make(map[string]bool, len(byFile))
	rows[config.GlobalFile] = true
	for _, f := range loadedFiles(cfg) {
		rows[f] = true
	}
	for f := range byFile {
		rows[f] = true
	}

	names := make([]string, 0, len(rows))
	for f := range rows {
		names = append(names, f)
	}
	// The global file leads, then everything else alphabetically, so the table
	// reads the same way every run regardless of map order.
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == config.GlobalFile) != (names[j] == config.GlobalFile) {
			return names[i] == config.GlobalFile
		}
		return names[i] < names[j]
	})

	for _, f := range names {
		t := byFile[f]
		r.FileStatus(f, 0, t.errs, t.warns)
	}
	return len(names)
}

// loadedFiles lists every config file that parsed into a unit.
func loadedFiles(cfg *config.Config) []string {
	files := make([]string, 0,
		len(cfg.Request)+len(cfg.Form)+len(cfg.Klyft)+len(cfg.View))
	for _, v := range cfg.Request {
		files = append(files, v.File)
	}
	for _, v := range cfg.Form {
		files = append(files, v.File)
	}
	for _, v := range cfg.Klyft {
		files = append(files, v.File)
	}
	for _, v := range cfg.View {
		files = append(files, v.File)
	}
	return files
}

// resolveDir turns a possibly-relative config path into an absolute one, so
// output names a path the reader can act on.
func resolveDir(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	return abs
}

func cmdServe(args []string) int {
	fs, dir := configFlags("serve")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	r := cli.NewStdoutReporter()
	r.Banner()
	r.Header("serve", resolveDir(*dir))
	r.Errorf("not implemented yet")
	return 1
}

func cmdApply(args []string) int {
	fs, dir := configFlags("apply")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	r := cli.NewStdoutReporter()
	r.Header("apply", resolveDir(*dir))
	r.Errorf("not implemented yet")
	return 1
}

func cmdInstall(args []string) int {
	fs, dir := configFlags("install")
	andStart := fs.Bool("and-start", false, "start the service after installing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = andStart
	r := cli.NewStdoutReporter()
	r.Header("install", resolveDir(*dir))
	r.Errorf("not implemented yet")
	return 1
}

func cmdDebug(args []string) int {
	fs, dir := configFlags("debug")
	allowWrite := fs.Bool("allow-write", false, "permit write requests in debug mode")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = allowWrite
	r := cli.NewStdoutReporter()
	r.Header("debug", resolveDir(*dir))
	r.Errorf("not implemented yet")
	return 1
}

// version is set at build time via -ldflags.
var version = "dev"

func cmdVersion() int {
	fmt.Println("klyft " + version) //nolint:forbidigo // version output is deliberately bare for scripting
	return 0
}
