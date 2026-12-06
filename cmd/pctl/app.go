package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	"github.com/emergingrobotics/powerctl/version"
)

// Exit codes from VISION.md section 6.5.
const (
	ExitOK      = 0
	ExitUsage   = 1
	ExitFailure = 2
	ExitRefused = 3
)

const cacheDirectoryName = "pctl"

// Environment is everything run needs from the process, injectable for tests.
type Environment struct {
	Stdin      io.Reader
	Stdout     io.Writer
	Stderr     io.Writer
	Getenv     func(string) string
	LookupEnv  credentials.LookupFunc
	IsTerminal func() bool
	HomeDir    string
	Registry   *powerctl.Registry
	Clock      powerctl.Clock
}

type app struct {
	options GlobalOptions
	env     Environment
	printer *printer
}

// command is one row of the router table. Later tasks add rows.
type command struct {
	name    string
	summary string
	run     func(ctx context.Context, a *app, words []string) int
}

// errUsage marks errors that exit with ExitUsage; every error does today, but
// later tasks need to tell it apart from ExitFailure and ExitRefused.
var errUsage = errors.New("usage")

// failing adapts a handler that reports a single error; any error exits with ExitUsage.
func failing(handler func(ctx context.Context, a *app, words []string) error) func(context.Context, *app, []string) int {
	return func(ctx context.Context, a *app, words []string) int {
		if err := handler(ctx, a, words); err != nil {
			return reportError(a.env, err)
		}
		return ExitOK
	}
}

func commandTable() []command {
	return []command{
		{name: "help", summary: "show this help", run: failing(runHelp)},
		{name: "version", summary: "print version information", run: failing(runVersion)},
		{name: "config path", summary: "print the resolved config and groups file paths", run: failing(runConfigPath)},
		{name: "config init", summary: "write starter config and groups files", run: func(_ context.Context, a *app, _ []string) int { return a.cmdConfigInit() }},
		{name: "config validate", summary: "validate config and groups files, no network", run: func(_ context.Context, a *app, _ []string) int { return a.cmdConfigValidate() }},
		{name: "config check", summary: "reach every controller and confirm auth and channels", run: func(ctx context.Context, a *app, _ []string) int { return a.cmdConfigCheck(ctx) }},
		{name: "status", summary: "read state of things or targets (all when none given)", run: func(ctx context.Context, a *app, words []string) int { return a.cmdStatus(ctx, words) }},
		{name: "list", summary: "list every thing and group", run: func(_ context.Context, a *app, _ []string) int { return a.cmdList() }},
		{name: "groups", summary: "list groups, or show one group's actions", run: func(_ context.Context, a *app, words []string) int { return a.cmdGroups(words) }},
		{name: "colors", summary: "list named colors", run: func(_ context.Context, a *app, _ []string) int { return a.cmdColors() }},
		{name: "probe", summary: "identify a device at an address and print a config snippet", run: func(ctx context.Context, a *app, words []string) int { return a.cmdProbe(ctx, words) }},
		{name: "completion", summary: "print a bash, zsh or fish completion script", run: func(_ context.Context, a *app, words []string) int { return a.cmdCompletion(words) }},
		{name: "levels", summary: "list named brightness levels", run: func(_ context.Context, a *app, _ []string) int { return a.cmdLevels() }},
		{name: installSkillCommand, summary: "install pctl's agent skill into the skills store ([--dir DIR] [-f])", run: skillCommandFromTable(installSkillCommand)},
		{name: printSkillCommand, summary: "print pctl's agent skill (SKILL.md) to stdout", run: skillCommandFromTable(printSkillCommand)},
	}
}

// findCommand matches the longest command name that prefixes the words and
// returns the words after it.
func findCommand(words []string) (command, []string, bool) {
	var best command
	bestLength := 0
	for _, candidate := range commandTable() {
		nameWords := strings.Fields(candidate.name)
		if len(nameWords) > len(words) || len(nameWords) <= bestLength {
			continue
		}
		if strings.Join(words[:len(nameWords)], " ") == candidate.name {
			best, bestLength = candidate, len(nameWords)
		}
	}
	if bestLength == 0 {
		return command{}, nil, false
	}
	return best, words[bestLength:], true
}

func run(ctx context.Context, args []string, env Environment) int {
	if len(args) > 0 && args[0] == hiddenCompleteCommand {
		return runHiddenComplete(args[1:], env)
	}
	if code, handled := runSkillCommand(args, env); handled {
		return code
	}
	// --version prints the bare X.Y.Z, as release tooling (the Homebrew
	// formula test, status scripts) expects; `pctl version` keeps its
	// "pctl X.Y.Z" and JSON forms. -v is --verbose, so there is no short form.
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintln(env.Stdout, version.Version)
		return ExitOK
	}
	options, words, err := parseArgs(args)
	if err != nil {
		return reportError(env, err)
	}
	printer, err := newPrinter(env.Stdout, env.Stderr, options.Output, options.Quiet)
	if err != nil {
		return reportError(env, err)
	}
	a := &app{options: options, env: env, printer: printer}

	if options.Help {
		return failing(runHelp)(ctx, a, words)
	}
	if len(words) == 0 {
		fmt.Fprint(env.Stderr, usageText())
		return ExitUsage
	}
	if entry, rest, found := findCommand(words); found {
		return entry.run(ctx, a, rest)
	}
	// "config" is reserved, so a bare or misspelled config subcommand can only
	// be a usage mistake, never a target.
	if words[0] == configCommand {
		if len(words) > 1 {
			fmt.Fprintf(env.Stderr, "pctl: unknown config subcommand %q\n", words[1])
		}
		fmt.Fprint(env.Stderr, configUsageText())
		return ExitUsage
	}
	manager, err := a.loadManager()
	if err != nil {
		return reportError(env, err)
	}
	return a.runTarget(ctx, manager, words)
}

func reportError(env Environment, err error) int {
	fmt.Fprintf(env.Stderr, "pctl: %v\n", err)
	return ExitUsage
}

func (a *app) locator() config.Locator {
	return config.Locator{
		Getenv:     a.env.Getenv,
		HomeDir:    a.env.HomeDir,
		SystemDir:  "/etc/pctl",
		FileExists: fileExists,
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func (a *app) loadConfig() (*config.Config, error) {
	paths, err := a.locator().Resolve(a.options.ConfigPath, a.options.GroupsPath)
	if err != nil {
		return nil, err
	}
	return config.Load(paths)
}

func (a *app) loadManager() (*powerctl.Manager, error) {
	cfg, err := a.loadConfig()
	if err != nil {
		return nil, err
	}
	cacheRoot, err := os.UserCacheDir()
	if err != nil {
		cacheRoot = filepath.Join(a.env.HomeDir, ".cache")
	}
	managerOptions := []powerctl.Option{
		powerctl.WithLookup(a.env.LookupEnv),
		powerctl.WithCacheDir(filepath.Join(cacheRoot, cacheDirectoryName)),
		powerctl.WithClock(a.env.Clock),
	}
	if a.options.Timeout > 0 {
		managerOptions = append(managerOptions, powerctl.WithTimeout(a.options.Timeout))
	}
	if a.options.Verbose {
		managerOptions = append(managerOptions, powerctl.WithLogger(slog.New(slog.NewTextHandler(a.env.Stderr, nil))))
	}
	return powerctl.New(cfg, a.env.Registry, managerOptions...)
}

func runVersion(_ context.Context, a *app, _ []string) error {
	return a.printer.Query(fmt.Sprintf("pctl %s\n", version.Version), map[string]string{"version": version.Version})
}

func runConfigPath(_ context.Context, a *app, _ []string) error {
	located, err := a.locator().Resolve(a.options.ConfigPath, a.options.GroupsPath)
	if err != nil {
		return err
	}
	// Paths must print even for a config that fails validation, since that is
	// when someone needs to know which file was read.
	paths, err := config.ResolvePaths(located)
	if err != nil {
		return err
	}
	groups := paths.Groups
	if groups == "" {
		groups = "(none)"
	}
	return a.printer.Query(
		fmt.Sprintf("config: %s\ngroups: %s\n", paths.Config, groups),
		map[string]string{"config": paths.Config, "groups": paths.Groups},
	)
}

func runHelp(_ context.Context, a *app, _ []string) error {
	_, err := io.WriteString(a.env.Stdout, usageText())
	return err
}

const configCommand = "config"

// writeCommands lists entries with their summaries in one aligned column.
func writeCommands(text *strings.Builder, entries []command) {
	width := 0
	for _, entry := range entries {
		width = max(width, len(entry.name))
	}
	for _, entry := range entries {
		fmt.Fprintf(text, "  %-*s  %s\n", width, entry.name, entry.summary)
	}
}

func configUsageText() string {
	var text strings.Builder
	text.WriteString("Usage:\n  pctl [global flags] config <subcommand>\n\nSubcommands:\n")
	var entries []command
	for _, entry := range commandTable() {
		if strings.HasPrefix(entry.name, configCommand+" ") {
			entries = append(entries, entry)
		}
	}
	writeCommands(&text, entries)
	return text.String()
}

func usageText() string {
	var text strings.Builder
	text.WriteString("Usage:\n  pctl [global flags] <target> [action] [value...]\n  pctl [global flags] <command> [args...]\n\nCommands:\n")
	writeCommands(&text, commandTable())
	text.WriteString(`
Global flags:
  --config <path>         config file override
  --groups <path>         groups file override
  -o, --output text|json  output format
  -f, --force             allow off/cycle on protected things without a prompt
  -n, --dry-run           print the operations that would run, touch nothing
  -t, --timeout <dur>     per-operation timeout
  -v, --verbose           log requests (credentials redacted)
  -q, --quiet             print nothing on success
  -h, --help              print this help
  --version               print the bare version (X.Y.Z) and exit

Exit codes:
  0  every target succeeded
  1  usage or config error, nothing attempted
  2  at least one target failed
  3  refused: a protected thing needed --force
`)
	return text.String()
}
