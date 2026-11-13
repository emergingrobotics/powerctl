package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
)

const hiddenCompleteCommand = "__complete"

var (
	configSubcommands = []string{"init", "validate", "check", "path"}
	completionShells  = []string{"bash", "zsh", "fish"}
)

// Each script hands the words typed so far, current word last, to
// "pctl __complete" so candidates always come from the live config. The bash
// script sticks to bash 3.2, the version macOS ships.
var completionScripts = map[string]string{
	"bash": `_pctl_complete() {
    local line
    COMPREPLY=()
    while IFS= read -r line; do
        COMPREPLY+=("$line")
    done < <(pctl __complete "${COMP_WORDS[@]:1:$COMP_CWORD}" 2>/dev/null)
}
complete -F _pctl_complete pctl
`,
	"zsh": `#compdef pctl
_pctl() {
    local -a candidates
    candidates=( ${(f)"$(pctl __complete "${(@)words[2,CURRENT]}" 2>/dev/null)"} )
    compadd -a candidates
}
compdef _pctl pctl
`,
	"fish": `function __pctl_complete
    set -l typed (commandline -opc)[2..-1]
    set -l current (commandline -ct)
    pctl __complete $typed "$current" 2>/dev/null
end
complete -c pctl -f -a '(__pctl_complete)'
`,
}

func (a *app) cmdCompletion(words []string) int {
	if len(words) != 1 {
		return reportError(a.env, fmt.Errorf("%w: completion takes one shell name: %s", errUsage, strings.Join(completionShells, ", ")))
	}
	script, found := completionScripts[words[0]]
	if !found {
		return reportError(a.env, fmt.Errorf("%w: unknown shell %q (want %s)", errUsage, words[0], strings.Join(completionShells, ", ")))
	}
	if err := a.printer.Query(script, map[string]string{"shell": words[0], "script": script}); err != nil {
		return reportError(a.env, err)
	}
	return ExitOK
}

// runHiddenComplete handles "pctl __complete <words...>" ahead of normal flag
// parsing, because the current word may be a half-typed flag that parseArgs
// would reject. Anything that goes wrong yields no candidates, since stderr
// output in the middle of a tab press corrupts the user's prompt.
func runHiddenComplete(args []string, environment Environment) int {
	typed := args
	current := ""
	if len(typed) > 0 {
		current = typed[len(typed)-1]
		typed = typed[:len(typed)-1]
	}
	options, words, err := parseArgs(typed)
	if err != nil {
		return ExitOK
	}
	options.Verbose = false
	a := &app{options: options, env: environment}
	return a.cmdComplete(append(words, current))
}

// cmdComplete prints candidates for the last word in words, which is the
// partial word being completed, possibly empty.
func (a *app) cmdComplete(words []string) int {
	current := words[len(words)-1]
	preceding := words[:len(words)-1]
	if strings.HasPrefix(current, "-") {
		return ExitOK
	}

	var candidates []string
	switch {
	case len(preceding) == 0:
		candidates = a.firstWordCandidates()
	case preceding[0] == "config" && len(preceding) == 1:
		candidates = configSubcommands
	case preceding[0] == "completion" && len(preceding) == 1:
		candidates = completionShells
	default:
		candidates = a.actionCandidates(preceding[0])
	}

	var matching []string
	for _, candidate := range candidates {
		if strings.HasPrefix(candidate, current) {
			matching = append(matching, candidate)
		}
	}
	sort.Strings(matching)
	matching = slices.Compact(matching)
	for _, candidate := range matching {
		fmt.Fprintln(a.env.Stdout, candidate)
	}
	return ExitOK
}

func (a *app) firstWordCandidates() []string {
	manager, err := a.loadManager()
	if err != nil {
		return nil
	}
	candidates := slices.Clone(config.ReservedCommandNames)
	for _, thing := range manager.Things() {
		candidates = append(candidates, thing.Name)
		candidates = append(candidates, thing.Aliases...)
	}
	candidates = append(candidates, sortedKeys(manager.Config().Groups)...)
	return candidates
}

// actionCandidates lists what may follow target. Anything that is not a known
// target, or any config failure, yields nothing.
func (a *app) actionCandidates(target string) []string {
	if slices.Contains(config.ReservedCommandNames, target) {
		return nil
	}
	manager, err := a.loadManager()
	if err != nil {
		return nil
	}
	resolved, err := manager.Config().Resolve(strings.ToLower(target))
	if err != nil {
		return nil
	}
	candidates := slices.Clone(config.BuiltinActionNames)
	if resolved.Kind == config.TargetGroup {
		candidates = append(candidates, sortedKeys(manager.Config().Groups[resolved.Name].Actions)...)
	}
	vocabulary := manager.Vocabulary()
	candidates = append(candidates, sortedKeys(vocabulary.Levels)...)
	candidates = append(candidates, sortedKeys(vocabulary.Colors)...)
	return candidates
}
