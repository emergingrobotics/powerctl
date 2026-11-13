package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
)

// runTarget handles "pctl <target> [action...]". A group's named action is
// handed to runGroupAction; everything else is a built-in action.
func (a *app) runTarget(ctx context.Context, manager *powerctl.Manager, words []string) int {
	targetWord, actionWords := words[0], words[1:]

	resolved, err := manager.Config().Resolve(targetWord)
	if err != nil {
		var unknown *config.UnknownNameError
		if errors.As(err, &unknown) {
			return reportError(a.env, unknownTargetError(manager, targetWord))
		}
		return reportError(a.env, err)
	}
	var groupActionNames []string
	if resolved.Kind == config.TargetGroup {
		groupActionNames = sortedKeys(manager.Config().Groups[resolved.Name].Actions)
		if len(actionWords) == 1 {
			if name, found := matchGroupAction(groupActionNames, actionWords[0]); found {
				return a.runGroupAction(ctx, manager, resolved.Name, name)
			}
		}
	}
	action, err := powerctl.ParseActionWords(actionWords)
	if err != nil {
		return reportError(a.env, err)
	}
	if err := checkSetWords(manager.Vocabulary(), action, groupActionNames); err != nil {
		return reportError(a.env, err)
	}

	if a.options.DryRun {
		plan, err := manager.Plan(ctx, targetWord, action, powerctl.PlanOptions{ReadState: false})
		if err != nil {
			return reportError(a.env, err)
		}
		if err := a.printer.dryRun(plan); err != nil {
			return reportError(a.env, err)
		}
		return ExitOK
	}

	plan, err := manager.Plan(ctx, targetWord, action, powerctl.PlanOptions{ReadState: true})
	if err != nil {
		return reportError(a.env, err)
	}
	authorization, err := a.authorize(ctx, plan)
	if err != nil {
		return reportError(a.env, err)
	}
	declined := authorization.prompted && !authorization.Confirmed
	report := manager.Execute(ctx, plan, authorization.Authorization)

	printReport := a.printer.report
	if action.Kind == powerctl.ActionStatus {
		printReport = a.printer.statusReport
	}
	if err := printReport(report); err != nil {
		return reportError(a.env, err)
	}
	a.explainRefusals(report, plan, declined)
	return report.ExitCode()
}

// consent is the Authorization a run goes ahead with, plus whether the user
// was asked, so a refusal can tell "you said no" apart from "use --force".
type consent struct {
	powerctl.Authorization
	prompted bool
}

// authorize decides what consent the plan runs with. --force covers every
// protected thing. Otherwise confirm-mode things can be approved at a prompt,
// but only on a terminal; force-mode things are never promptable.
func (a *app) authorize(ctx context.Context, plan *powerctl.Plan) (consent, error) {
	if a.options.Force {
		return consent{Authorization: powerctl.Authorization{Force: true}}, nil
	}
	var promptable []powerctl.Operation
	for _, operation := range plan.NeedsAuthorization() {
		if operation.Err == nil && operation.Thing.Protect == config.ProtectConfirm {
			promptable = append(promptable, operation)
		}
	}
	if len(promptable) == 0 || !a.env.IsTerminal() {
		return consent{}, nil
	}
	lines := make([]string, len(promptable))
	for index, operation := range promptable {
		lines[index] = fmt.Sprintf("%s  %s", operation.Thing.Name, operation)
	}
	confirmed, err := confirm(ctx, a.env, confirmationPrompt(lines))
	if err != nil {
		return consent{}, err
	}
	return consent{Authorization: powerctl.Authorization{Confirmed: confirmed}, prompted: true}, nil
}

func confirmationPrompt(lines []string) string {
	var prompt strings.Builder
	prompt.WriteString("Protected things:\n")
	for _, line := range lines {
		fmt.Fprintf(&prompt, "  %s\n", line)
	}
	prompt.WriteString("Proceed? [y/N] ")
	return prompt.String()
}

// explainRefusals tells the user how to proceed, on stderr so scripts reading
// stdout see only the report. A confirm-mode thing refused because the user
// answered no at the prompt is reported as such; telling them to use --force
// would second-guess an answer they just gave.
func (a *app) explainRefusals(report powerctl.Report, plan *powerctl.Plan, declined bool) {
	protection := make(map[string]config.ProtectMode, len(plan.Operations))
	for _, operation := range plan.Operations {
		protection[operation.Thing.Name] = operation.Thing.Protect
	}
	var notConfirmed, refused []string
	for _, result := range report.Results {
		switch {
		case result.Status != powerctl.StatusRefused:
		case declined && protection[result.Thing] == config.ProtectConfirm:
			notConfirmed = append(notConfirmed, result.Thing)
		default:
			refused = append(refused, result.Thing)
		}
	}
	if len(notConfirmed) > 0 {
		fmt.Fprintf(a.env.Stderr, "pctl: not confirmed: %s\n", strings.Join(notConfirmed, ", "))
	}
	if len(refused) > 0 {
		fmt.Fprintf(a.env.Stderr, "pctl: refused protected things: %s (use --force to override)\n", strings.Join(refused, ", "))
	}
}

func unknownTargetError(manager *powerctl.Manager, word string) error {
	message := (&powerctl.UnknownTargetError{Name: word}).Error()
	if names := suggest(word, targetNames(manager)); len(names) > 0 {
		message += "; did you mean: " + strings.Join(names, ", ")
	}
	return fmt.Errorf("%s", message)
}

func targetNames(manager *powerctl.Manager) []string {
	var names []string
	for _, thing := range manager.Things() {
		names = append(names, thing.Name)
		names = append(names, thing.Aliases...)
	}
	for name := range manager.Config().Groups {
		names = append(names, name)
	}
	return names
}

// checkSetWords turns a word that is neither a level nor a color into an
// error carrying suggestions; the library's own error has none.
// extraCandidates are further words worth suggesting for a bare unknown word,
// such as a group's action names.
func checkSetWords(vocabulary powerctl.Vocabulary, action powerctl.Action, extraCandidates []string) error {
	if action.Kind != powerctl.ActionSet {
		return nil
	}
	levelNames, colorNames := sortedKeys(vocabulary.Levels), sortedKeys(vocabulary.Colors)
	check := func(word string, isLevel, isColor bool) error {
		_, levelErr := vocabulary.Level(word)
		_, colorErr := vocabulary.Color(word)
		if (!isLevel || levelErr != nil) && (!isColor || colorErr != nil) {
			var candidates []string
			if isLevel {
				candidates = append(candidates, levelNames...)
			}
			if isColor {
				candidates = append(candidates, colorNames...)
			}
			if isLevel && isColor {
				candidates = append(candidates, extraCandidates...)
			}
			message := fmt.Sprintf("%q is not a known level or color", word)
			if names := suggest(word, candidates); len(names) > 0 {
				message += "; did you mean: " + strings.Join(names, ", ")
			}
			return fmt.Errorf("%s", message)
		}
		return nil
	}
	if action.Level != "" {
		if err := check(action.Level, true, false); err != nil {
			return err
		}
	}
	if action.Color != "" {
		if err := check(action.Color, false, true); err != nil {
			return err
		}
	}
	for _, word := range action.Values {
		if err := check(word, true, true); err != nil {
			return err
		}
	}
	return nil
}

func matchGroupAction(actionNames []string, word string) (string, bool) {
	for _, name := range actionNames {
		if strings.EqualFold(name, word) {
			return name, true
		}
	}
	return "", false
}

func sortedKeys[V any](entries map[string]V) []string {
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
