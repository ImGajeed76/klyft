package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/service"
)

const (
	apiOnlyFlag = "--api-only"
	helpFlag    = "--help"
	dryRunFlag  = "--dry-run"
	startFlag   = "--start"
	purgeFlag   = "--purge"
)

type options struct {
	logLevel                                  slog.Level
	levelSet                                  bool
	name, dir, export                         string
	port                                      int
	verbose, help, start, dry, purge, apiOnly bool
}

type usageError struct{ message, hint string }

func usageProblem(name, message string) *usageError {
	return &usageError{message, "klyft " + name + " --help"}
}

func unknown(o options, args []string) *usageError {
	message := fmt.Sprintf("Unknown command %q.", o.name)
	if !o.help {
		if info, err := os.Stat(o.name); err == nil && info.IsDir() {
			return &usageError{"Put serve before the project directory.", correction(cmdServeName, append([]string{o.name}, args...))}
		}
	}
	match := config.NearestName(o.name, commandNames())
	if match == "" {
		return &usageError{message, "klyft " + helpFlag}
	}
	if o.help {
		return usageProblem(match, message)
	}
	return &usageError{message, correction(match, args)}
}

// Only suggest an invocation the parser accepts. A misspelling must never
// lead to an actual install or removal, even with repeated boolean flags.
func correction(name string, args []string) string {
	o, problem := parse(append([]string{name}, args...))
	if problem != nil || o.help || (!o.dry && (name == cmdInstallName || name == cmdUninstallName)) {
		return "klyft " + name + " --help"
	}
	return commandLine(name, args)
}

func commandLine(name string, args []string) string {
	words := make([]string, 0, 2+len(args))
	words = append(words, "klyft", name)
	for _, arg := range args {
		words = append(words, shellArg(arg))
	}
	return strings.Join(words, " ")
}

// Let each command's flag definitions distinguish a misplaced command
// from an option value that happens to be a command name.
func misplacedCommand(args []string) *usageError {
	for _, spec := range commands {
		fs := flag.NewFlagSet(spec.name, flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		spec.flags(fs, &options{})
		if err := fs.Parse(args); err != nil || fs.Arg(0) != spec.name {
			continue
		}
		i := len(args) - fs.NArg()
		if i > 0 && args[i-1] != "--" {
			return &usageError{"Put the command before its options.", correction(spec.name, slices.Concat(args[:i], args[i+1:]))}
		}
	}
	return nil
}

func parse(args []string) (options, *usageError) {
	if len(args) == 0 {
		return parseHelp(nil)
	}
	o := options{name: cmdServeName, logLevel: slog.LevelError}
	implicit := strings.HasPrefix(args[0], "-")
	switch args[0] {
	case "-v", "--version":
		implicit = false
		o.name = cmdVersionName
		args = args[1:]
	case cmdHelpName, helpFlag, "-h", "-help":
		return parseHelp(args[1:])
	default:
		if !implicit {
			o.name = args[0]
			args = args[1:]
		}
	}
	spec, ok := commandByName(o.name)
	if !ok {
		return o, unknown(o, args)
	}
	fs := flag.NewFlagSet(o.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	spec.flags(fs, &o)
	rest, issue := o.readFlags(fs, args)
	if issue == nil {
		issue = o.directory(spec, rest, implicit)
	}
	if issue != nil {
		if implicit {
			if order := misplacedCommand(args); order != nil {
				return o, order
			}
		}
		return o, issue
	}
	if o.name == cmdDemoName {
		return o, o.checkDemo()
	}
	return o, nil
}

func (o options) checkDemo() *usageError {
	if o.export != "" && (o.dir != "" || o.apiOnly || o.port != 0 || o.levelSet) {
		return usageProblem(o.name, "Use --export on its own to write the Skiff files.")
	}
	if o.apiOnly && o.dir != "" {
		return usageProblem(o.name, "Use --api-only without a project directory.")
	}
	return nil
}

func parseHelp(args []string) (options, *usageError) {
	o := options{help: true}
	if len(args) == 0 {
		return o, nil
	}
	if len(args) > 1 {
		return o, usageProblem(cmdHelpName, "Help takes one command.")
	}
	o.name = args[0]
	if o.name == "-h" || o.name == helpFlag {
		o.name = cmdHelpName
	}
	if _, ok := commandByName(o.name); !ok {
		return o, unknown(o, nil)
	}
	return o, nil
}

// Parse each run of flags so positional directories work on either side of
// options. After -- the remaining words are always positional.
func (o *options) readFlags(fs *flag.FlagSet, args []string) ([]string, *usageError) {
	all := args
	var rest []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			// flag collapses --name into -name in its errors. Keep the actual spelling.
			var option string
			if used := len(args) - fs.NArg(); used > 0 {
				option, _, _ = strings.Cut(args[used-1], "=")
			}
			return nil, o.flagProblem(fs, option, err, all)
		}
		tail := fs.Args()
		if len(tail) == 0 {
			break
		}
		if used := len(args) - len(tail); used > 0 && args[used-1] == "--" {
			rest = append(rest, tail...)
			break
		}
		rest = append(rest, tail[0])
		args = tail[1:]
	}
	return rest, nil
}

func (o *options) directory(spec command, rest []string, implicit bool) *usageError {
	if len(rest) > 0 && (implicit || !spec.positional) {
		return usageProblem(o.name, fmt.Sprintf("Unexpected argument %q for %s.", rest[0], o.name))
	}
	if len(rest) > 1 || (len(rest) > 0 && o.dir != "") {
		return usageProblem(o.name, "Specify one directory, either as an argument or with --config.")
	}
	if len(rest) > 0 {
		if rest[0] == "" {
			return usageProblem(o.name, "Expected a project directory.")
		}
		o.dir = rest[0]
	}
	if o.dir == "" && o.name != cmdDemoName {
		o.dir = "."
		if o.name == cmdInstallName {
			o.dir = service.ConfigDir
		}
	}
	return nil
}

func directoryFlag(target *string) func(string) error {
	return func(dir string) error {
		if dir == "" || strings.HasPrefix(dir, "-") {
			return errors.New("expected a directory (use ./ for paths starting with a dash)")
		}
		if *target != "" {
			return errors.New("specify the directory only once")
		}
		*target = dir
		return nil
	}
}

func (o *options) setPort(value string) error {
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	o.port = port
	return nil
}

func (o *options) flagProblem(fs *flag.FlagSet, option string, err error, args []string) *usageError {
	msg := err.Error()
	if bad, ok := strings.CutPrefix(msg, "flag provided but not defined: "); ok {
		if o.name == cmdVerifyName && bad == "-v" {
			fixed := slices.Clone(args)
			fixed[len(args)-fs.NArg()-1] = verboseFlag
			return &usageError{"Use --verbose to list checked files.", commandLine(o.name, fixed)}
		}
		message := fmt.Sprintf("Unknown option %q for %s.", option, o.name)
		if name := strings.TrimPrefix(bad, "-"); len(name) > 1 {
			var names []string
			fs.VisitAll(func(f *flag.Flag) {
				if f.Usage != "" {
					names = append(names, f.Name)
				}
			})
			if match := config.NearestName(name, names); match != "" {
				message += " Did you mean --" + match + "?"
			}
		}
		return usageProblem(o.name, message)
	}
	if strings.HasPrefix(msg, "flag needs an argument: ") {
		return usageProblem(o.name, "Missing value for "+option+".")
	}
	if _, detail, ok := strings.Cut(msg, ": "); ok && detail != "" && strings.HasPrefix(msg, "invalid value") {
		msg = strings.ToUpper(detail[:1]) + detail[1:] + "."
	}
	return usageProblem(o.name, msg)
}

func (o *options) setLogLevel(value string) error {
	switch strings.ToLower(value) {
	case "error", "warn", "info", "debug":
		o.levelSet = true
		return o.logLevel.UnmarshalText([]byte(value))
	default:
		return errors.New("choose a log level from error, warn, info, debug")
	}
}
