package main

import (
	"flag"

	"github.com/ImGajeed76/klyft/internal/cli"
)

const verboseFlag = "--verbose"

type command struct {
	name, summary, example string
	positional             bool
}

var commands = []command{
	{cmdDemoName, "Try Skiff with a simulated API", "klyft demo --export ./skiff", true},
	{cmdInitName, "Create starter files for your API", "klyft init dashboard", true},
	{cmdServeName, "Run the web UI", "klyft serve ./dashboard -p 8080", true},
	{cmdVerifyName, "Check a project offline", "klyft verify ./dashboard --verbose", true},
	{cmdApplyName, "Validate and request a reload", "klyft apply ./dashboard", true},
	{cmdInstallName, "Install the systemd service", "klyft install --dry-run", false},
	{cmdUninstallName, "Remove the systemd service and binary", "klyft uninstall --dry-run", false},
	{cmdVersionName, "Print the version", "klyft --version", false},
	{cmdHelpName, "Show help for a command", "klyft help serve", false},
}

func commandByName(name string) (command, bool) {
	for _, cmd := range commands {
		if cmd.name == name {
			return cmd, true
		}
	}
	return command{}, false
}

func commandNames() []string {
	names := make([]string, 0, len(commands))
	for _, cmd := range commands {
		names = append(names, cmd.name)
	}
	return names
}

// The same definitions drive parsing and help. Single-dash long flags are
// accepted by flag.FlagSet and omitted from the examples.
func (cmd command) flags(fs *flag.FlagSet, o *options) {
	if cmd.positional || cmd.name == cmdInstallName {
		desc := "Directory containing klyft.toml"
		if cmd.name == cmdInitName {
			desc = "Where to create the project"
		}
		if cmd.name == cmdInstallName {
			desc = "Service configuration directory (default /etc/klyft)"
		}
		fs.Func("config", desc, directoryFlag(&o.dir))
		fs.Func("c", "", directoryFlag(&o.dir))
	}
	if cmd.name == cmdInstallName || cmd.name == cmdUninstallName {
		fs.BoolVar(&o.dry, "dry-run", false, "Show the plan without changing anything")
	}
	switch cmd.name {
	case cmdServeName, cmdDemoName:
		desc := "Override server.port (fallback 55938)"
		if cmd.name == cmdDemoName {
			desc = "Web port (55938) or API port with --api-only (8500)"
			fs.BoolVar(&o.apiOnly, "api-only", false, "Run just the simulated API on localhost")
			fs.Func("export", "Write the Skiff configuration and exit", directoryFlag(&o.export))
		}
		fs.Func("log-level", "error (default), warn, info, debug", o.setLogLevel)
		fs.Func("port", desc, o.setPort)
		fs.Func("p", "", o.setPort)
	case cmdVerifyName:
		fs.BoolVar(&o.verbose, "verbose", false, "List each checked file")
	case cmdUninstallName:
		fs.BoolVar(&o.purge, "purge", false, "Also remove /etc/klyft and the installer-created account")
	case cmdInstallName:
		fs.BoolVar(&o.start, "start", false, "Enable at boot and start now (requires a valid project)")
		fs.BoolVar(&o.start, "and-start", false, "")
	}
	fs.BoolVar(&o.help, cmdHelpName, false, "Show this help")
	fs.BoolVar(&o.help, "h", false, "")
}

func (c console) help(name string) {
	if name == "" {
		c.out.Row("klyft", 6, cli.Description("Build a web UI for an HTTP API with TOML"))
		c.out.Row("Usage", 6, cli.Syntax("klyft")+" <command> [directory] [options]")
		c.out.Section("Commands")
		for _, cmd := range commands {
			c.out.Entry(cmd.name, 9, cmd.summary)
		}
		c.out.Section("Examples")
		c.out.Example("klyft demo")
		c.out.Example("klyft init dashboard")
		c.out.Example("klyft serve ./dashboard")
		c.out.Blank()
		c.out.Line(cli.Syntax("klyft serve") + cli.Description(" starts the current project."))
		c.out.Line(cli.Description("Choose a project by path or with ") + cli.Syntax("-c, --config") + " DIR.")
		c.out.Line(cli.Syntax("-h, --help") + cli.Description(" for help    ") + cli.Syntax("-v, --version") + cli.Description(" for version"))
		return
	}
	cmd, _ := commandByName(name)
	usage := cli.Syntax("klyft " + name)
	if cmd.positional {
		usage += " [directory]"
	}
	if name == cmdHelpName {
		usage += " [command]"
	}
	c.out.Row("Usage", 6, usage+" [options]")
	c.out.Blank()
	c.out.Line(cli.Description(cmd.summary + "."))
	if cmd.positional && name != cmdDemoName {
		c.out.Line(cli.Description("Omit the directory to use the current one."))
	}
	if name == cmdUninstallName {
		c.out.Line(cli.Description("Keeps your configuration and service account by default."))
		c.out.Line(cli.Description("Custom projects stay in place. Use --purge during removal. It cannot run afterwards."))
	}
	if name == cmdDemoName {
		c.out.Line(cli.Description("Pass an edited copy or omit the directory for the bundled example."))
		c.out.Line(cli.Description("Use made-up credentials. Stopping the demo clears its data."))
	}
	c.out.Section("Options")
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	cmd.flags(fs, &options{})
	for _, entry := range []struct{ key, label string }{
		{"config", "-c, --config DIR"},
		{"port", "-p, --port PORT"},
		{"log-level", "--log-level LEVEL"},
		{"export", "--export DIR"},
		{"api-only", apiOnlyFlag},
		{"verbose", verboseFlag},
		{"dry-run", dryRunFlag},
		{"start", startFlag},
		{"purge", purgeFlag},
		{cmdHelpName, "-h, --help"},
	} {
		if f := fs.Lookup(entry.key); f != nil {
			c.out.Entry(entry.label, 17, f.Usage)
		}
	}
	if name == cmdDemoName {
		c.out.Section("Examples")
		c.out.Example(cmd.example)
		c.out.Example("klyft demo ./skiff")
		c.out.Example("klyft demo --api-only")
		return
	}
	c.out.Section("Example")
	c.out.Example(cmd.example)
}
