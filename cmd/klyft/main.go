// Command klyft renders a web UI from TOML configuration files.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ImGajeed76/klyft/internal/cli"
	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/server"
	"github.com/ImGajeed76/klyft/internal/service"
)

// DefaultConfigDir is where klyft looks when nothing says otherwise.
const DefaultConfigDir = "/etc/klyft"

func main() {
	os.Exit(run(os.Args[1:]))
}

// The command names, as constants because each appears in the dispatch below,
// in the flag set it builds, and in the header it prints.
const (
	cmdServeName   = "serve"
	cmdVerifyName  = "verify"
	cmdApplyName   = "apply"
	cmdInstallName = "install"
	cmdDebugName   = "debug"
	cmdVersionName = "version"
	cmdHelpName    = "help"
)

// run returns the process exit code, so main stays a single line and everything
// below is testable without exiting the test binary.
func run(args []string) int {
	if len(args) == 0 {
		return cmdServe(nil)
	}

	command, rest := args[0], args[1:]
	switch command {
	case cmdServeName:
		// Bare `klyft` also serves, but "serve" is what a person types, so it
		// should not be an error.
		return cmdServe(rest)
	case cmdVerifyName:
		return cmdVerify(rest)
	case cmdApplyName:
		return cmdApply(rest)
	case cmdInstallName:
		return cmdInstall(rest)
	case cmdDebugName:
		return cmdDebug(rest)
	case cmdVersionName:
		return cmdVersion()
	case cmdHelpName, "-h", "--help":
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
	r.Line("  klyft, klyft serve    run the server")
	r.Line("  klyft verify          check the config and report problems")
	r.Line("  klyft apply           check, then reload the running server")
	r.Line("  klyft install         install the systemd service")
	r.Line("  klyft debug           run on its own port, refusing writes")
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
	fs, dir := configFlags(cmdVerifyName)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	r := cli.NewStdoutReporter()
	root := resolveDir(*dir)
	r.Header(cmdVerifyName, root)

	cfg, diags, err := config.LoadAndValidate(root)
	if err != nil {
		r.Errorf("%v", err)
		return 1
	}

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

	names := slices.Collect(maps.Keys(rows))
	// The global file leads, then everything else alphabetically, so the table
	// reads the same way every run regardless of map order.
	rank := func(name string) int {
		if name == config.GlobalFile {
			return 0
		}
		return 1
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b))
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
	fs, dir := configFlags(cmdServeName)
	port := fs.Int("port", 0, "override the configured port")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	return serve(*dir, *port, false, false)
}

// serve loads a config, refuses to start on an invalid one, and listens.
//
// Refusing rather than starting half-configured is deliberate: a klyft that
// boots with a broken config looks like it works until someone opens the one
// page that is wrong.
func serve(dir string, portOverride int, debug, allowWrite bool) int {
	r := cli.NewStdoutReporter()
	root := resolveDir(dir)

	name := cmdServeName
	if debug {
		name = cmdDebugName
	}
	r.Banner()
	r.Header(name, root)

	cfg, diags, err := config.LoadAndValidate(root)
	if err != nil {
		r.Errorf("%v", err)
		return 1
	}

	if diags.HasErrors() {
		r.Diagnostics(diags)
		r.Summary(len(cfg.Request)+len(cfg.Form)+len(cfg.Klyft)+len(cfg.View)+1, diags)
		r.Line("Not starting: fix the config and try again.")
		r.Blank()
		return 1
	}
	if _, warns := diags.Counts(); warns > 0 {
		r.Diagnostics(diags)
	}

	srv, err := server.New(server.Options{
		Config:     cfg,
		Root:       root,
		Logger:     slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})),
		Debug:      debug,
		AllowWrite: allowWrite,
	})
	if err != nil {
		r.Errorf("%v", err)
		return 1
	}

	if path := service.WritePIDFile(); path != "" {
		//nolint:errcheck // best-effort cleanup on the way out; a stale pid file is harmless
		defer os.Remove(path)
	}

	// SIGHUP reloads. The systemd unit's ExecReload sends exactly this, so
	// `klyft apply` and `systemctl reload klyft` are the same operation rather
	// than two that might diverge.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			//nolint:errcheck,gosec // Reload logs both failure paths and keeps the running config
			srv.Reload()
		}
	}()

	port := cfg.Global.PortOrDefault()
	if debug {
		port = cfg.Global.DebugPortOrDefault()
	}
	if portOverride > 0 {
		port = portOverride
	}
	bind := cfg.Global.BindOrDefault()
	addr := net.JoinHostPort(bind, strconv.Itoa(port))

	r.Line("listening on " + cli.Link("http://localhost:"+strconv.Itoa(port)))
	if cfg.Global.BindsBeyondLoopback() {
		r.Line("bound to " + bind + ", so anything that can reach this port can use the upstream")
	}
	if debug && !allowWrite {
		r.Line("debug mode: write requests are refused")
	}
	r.Blank()

	// No WriteTimeout on purpose. A view renders only after its whole request
	// chain has come back, and each of those is bounded by the config's own
	// api.timeout, so any figure here would be a second deadline racing the one
	// the config set, cutting off a page that was still legitimately working.
	// ReadTimeout and IdleTimeout bound what a client can hold open, which is
	// the part klyft can size without knowing anybody's upstream.
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	if err := httpSrv.ListenAndServe(); err != nil {
		r.Errorf("%v", err)
		return 1
	}
	return 0
}

// cmdApply validates a config and then asks the running server to reload it.
//
// Validating first is the whole point: a reload that lands a broken config is
// worse than one that never happens, because the server was working a moment
// ago and now is not.
func cmdApply(args []string) int {
	fs, dir := configFlags(cmdApplyName)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	r := cli.NewStdoutReporter()
	root := resolveDir(*dir)
	r.Header(cmdApplyName, root)

	cfg, diags, err := config.LoadAndValidate(root)
	if err != nil {
		r.Errorf("%v", err)
		return 1
	}

	if diags.HasErrors() {
		r.Diagnostics(diags)
		r.Summary(len(loadedFiles(cfg))+1, diags)
		r.Line("Not applying: the running config is untouched.")
		r.Blank()
		return 1
	}
	if _, warns := diags.Counts(); warns > 0 {
		r.Diagnostics(diags)
	}

	// A short bound: reloading is a signal, not work. Only the systemctl
	// fallback can block long enough to need it.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := service.Reload(ctx); err != nil {
		r.Errorf("%v", err)
		if errors.Is(err, service.ErrNotRunning) {
			r.Line("The config is valid. Start klyft and it will be picked up.")
			r.Blank()
		}
		return 1
	}

	r.Line("config reloaded")
	r.Blank()
	return 0
}

// cmdInstall writes the systemd unit and puts the binary where it belongs.
func cmdInstall(args []string) int {
	fs, dir := configFlags(cmdInstallName)
	andStart := fs.Bool("and-start", false, "start the service after installing")
	dryRun := fs.Bool("dry-run", false, "print what would happen and stop")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	r := cli.NewStdoutReporter()
	root := resolveDir(*dir)
	r.Banner()
	r.Header(cmdInstallName, root)

	plan, err := service.Plan(root)
	if err != nil {
		r.Errorf("%v", err)
		return 1
	}

	for _, step := range plan.Steps {
		r.Line("· " + step)
	}
	r.Blank()

	if *dryRun {
		r.Line("dry run: nothing was changed")
		r.Blank()
		return 0
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := service.Install(ctx, plan); err != nil {
		r.Errorf("%v", err)
		return 1
	}
	r.Line("installed " + service.UnitPath)

	if !*andStart {
		// Printing the commands rather than running them: starting a service is
		// the operator's call, and a tool that starts things unasked is a tool
		// people stop trusting with sudo.
		r.Blank()
		r.Line("To start it:")
		r.Line("  systemctl enable --now klyft")
		r.Blank()
		return 0
	}

	if err := service.Start(ctx); err != nil {
		r.Errorf("%v", err)
		return 1
	}
	r.Line("started")
	r.Blank()
	return 0
}

func cmdDebug(args []string) int {
	fs, dir := configFlags(cmdDebugName)
	allowWrite := fs.Bool("allow-write", false, "permit write requests in debug mode")
	port := fs.Int("port", 0, "override the debug port")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	return serve(*dir, *port, true, *allowWrite)
}

// version is set at build time via -ldflags.
var version = "dev"

func cmdVersion() int {
	fmt.Println("klyft " + version) //nolint:forbidigo // version output is deliberately bare for scripting
	return 0
}
