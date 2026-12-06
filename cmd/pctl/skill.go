package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/emergingrobotics/powerctl/internal/installskill"
	"github.com/emergingrobotics/powerctl/skill"
)

// The two subcommands fixed by the Skill Self-Installation Specification v0.7.
// Neither loads a config file, reads credentials or opens a connection, so a
// freshly obtained binary with no config can still hand out its skill.
const (
	installSkillCommand = "install-skill"
	printSkillCommand   = "print-skill"
)

// runSkillCommand handles `pctl install-skill ...` and `pctl print-skill ...`
// when the subcommand is the first argument, before the global flag parser
// runs: --dir is not a global flag, and these commands must not depend on
// anything the global path resolves. It reports false for any other command.
func runSkillCommand(args []string, env Environment) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case installSkillCommand:
		return runInstallSkill(args[1:], env.Stdout, env.Stderr), true
	case printSkillCommand:
		return runPrintSkill(args[1:], env.Stdout, env.Stderr), true
	}
	return 0, false
}

// skillCommandFromTable adapts a skill command for the command table, reached
// when global flags come first (`pctl -f install-skill`). Only the global
// --force carries over; --dir has to follow the subcommand.
func skillCommandFromTable(name string) func(context.Context, *app, []string) int {
	return func(_ context.Context, a *app, words []string) int {
		args := words
		if a.options.Force {
			args = append([]string{"--force"}, words...)
		}
		if name == installSkillCommand {
			return runInstallSkill(args, a.env.Stdout, a.env.Stderr)
		}
		return runPrintSkill(args, a.env.Stdout, a.env.Stderr)
	}
}

func runInstallSkill(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet(installSkillCommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var force bool
	flags.BoolVar(&force, "force", false, "")
	flags.BoolVar(&force, "f", false, "")
	dir := flags.String("dir", "", "")
	if code, done := parseSkillFlags(flags, args, stdout, stderr, installSkillUsage); done {
		return code
	}

	dirGiven := false
	flags.Visit(func(set *flag.Flag) { dirGiven = dirGiven || set.Name == "dir" })
	var (
		store string
		err   error
	)
	if dirGiven {
		// An empty --dir (usually an unset shell variable) must never quietly
		// mean "the default store".
		if *dir == "" {
			fmt.Fprintf(stderr, "pctl: %s: --dir must not be empty\n%s", installSkillCommand, installSkillUsage)
			return ExitUsage
		}
		store, err = installskill.DirPath(*dir)
	} else {
		store, err = installskill.StorePath()
	}
	if err != nil {
		fmt.Fprintf(stderr, "pctl: %s: %v\n", installSkillCommand, err)
		return ExitFailure
	}

	outcome, path, err := installskill.Install(skill.FS(), skill.Name, store, force)
	if errors.Is(err, installskill.ErrConflict) {
		fmt.Fprintf(stderr, "pctl: %s: %v\n", installSkillCommand, err)
		return ExitRefused
	}
	if err != nil {
		fmt.Fprintf(stderr, "pctl: %s: %v\n", installSkillCommand, err)
		return ExitFailure
	}
	switch outcome {
	case installskill.Unchanged:
		fmt.Fprintf(stdout, "skill %s already up to date at %s; nothing changed\n", skill.Name, path)
	case installskill.Replaced:
		fmt.Fprintf(stdout, "replaced skill %s at %s\n", skill.Name, path)
	default:
		fmt.Fprintf(stdout, "installed skill %s at %s\n", skill.Name, path)
	}
	return ExitOK
}

func runPrintSkill(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet(printSkillCommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	if code, done := parseSkillFlags(flags, args, stdout, stderr, printSkillUsage); done {
		return code
	}
	data, err := skill.MD()
	if err != nil {
		fmt.Fprintf(stderr, "pctl: %s: reading the embedded skill: %v\n", printSkillCommand, err)
		return ExitFailure
	}
	if _, err := stdout.Write(data); err != nil {
		fmt.Fprintf(stderr, "pctl: %s: %v\n", printSkillCommand, err)
		return ExitFailure
	}
	return ExitOK
}

// parseSkillFlags parses a skill command's flags. It reports done with the exit
// code for -h/--help (usage on stdout, exit 0), an unknown flag or a positional
// argument (usage error).
func parseSkillFlags(flags *flag.FlagSet, args []string, stdout, stderr io.Writer, usage string) (int, bool) {
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, usage)
		return ExitOK, true
	}
	if err == nil && flags.NArg() > 0 {
		err = fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if err != nil {
		fmt.Fprintf(stderr, "pctl: %s: %v\n%s", flags.Name(), err, usage)
		return ExitUsage, true
	}
	return 0, false
}

const installSkillUsage = `Usage: pctl install-skill [--dir DIR] [-f|--force]

Install the agent skill that teaches an AI agent to use pctl into the skills
store: $SM_DEFAULT_STORE_DIR when set (a leading ~/ expands to $HOME; empty or
relative is an error, with no fallback), else ~/skills. Only <store>/pctl is
written. Agents that read only their own skills folder see it after a mirror
step such as ` + "`sm sync`" + `. Needs no config file, credentials or network.

  --dir DIR     install into DIR instead, for this run only (~ expands to
                $HOME; a relative DIR is taken from the current directory; an
                empty DIR is a usage error). DIR is not the store: sm reads it
                only once a config lists it in "sources".
  -f, --force   replace an existing copy that differs from the carried skill

An identical copy already installed is a successful no-op. Never prompts.

Exit codes:
  0  installed, replaced, or already up to date
  1  usage error, including an empty --dir
  2  failure: the store could not be resolved or written
  3  refused: a different copy is installed and --force was not given
`

const printSkillUsage = `Usage: pctl print-skill

Write the carried agent skill's SKILL.md to stdout, exact bytes and nothing
else. Reads only the copy inside this binary; changes nothing on disk. Needs no
config file, credentials or network.

Exit codes:
  0  SKILL.md written to stdout
  1  usage error
  2  failure: the embedded skill could not be read or written out
`
