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

const emptyColumn = "-"

type jsonThing struct {
	Name         string   `json:"name"`
	Aliases      []string `json:"aliases"`
	Location     string   `json:"location"`
	Capabilities []string `json:"capabilities"`
	Protect      string   `json:"protect"`
	Description  string   `json:"description,omitempty"`
}

type jsonGroupSummary struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
	Actions []string `json:"actions"`
}

type jsonGroupStep struct {
	Step        int    `json:"step"`
	Target      string `json:"target"`
	Action      string `json:"action"`
	Delay       string `json:"delay,omitempty"`
	StopOnError bool   `json:"stop_on_error,omitempty"`
}

type jsonGroupAction struct {
	Name  string          `json:"name"`
	Steps []jsonGroupStep `json:"steps"`
}

type jsonGroupDetail struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Members     []string          `json:"members"`
	Actions     []jsonGroupAction `json:"actions"`
}

type jsonColor struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type jsonLevel struct {
	Name    string `json:"name"`
	Percent int    `json:"percent"`
}

type jsonValidation struct {
	OK       bool     `json:"ok"`
	Warnings []string `json:"warnings"`
	Errors   []string `json:"errors"`
}

func (a *app) cmdStatus(ctx context.Context, words []string) int {
	manager, err := a.loadManager()
	if err != nil {
		return reportError(a.env, err)
	}
	report, err := manager.Status(ctx, words...)
	if err != nil {
		var unknown *powerctl.UnknownTargetError
		if errors.As(err, &unknown) {
			return reportError(a.env, unknownTargetError(manager, unknown.Name))
		}
		return reportError(a.env, err)
	}
	if err := a.printer.statusReport(report); err != nil {
		return reportError(a.env, err)
	}
	return report.ExitCode()
}

func (a *app) cmdList() int {
	manager, err := a.loadManager()
	if err != nil {
		return reportError(a.env, err)
	}
	things := manager.Things()
	var text strings.Builder
	writer := newColumnWriter(&text)
	fmt.Fprintln(writer, "NAME\tALIASES\tLOCATION\tCAPABILITIES\tPROTECT")
	value := make([]jsonThing, len(things))
	for index, thing := range things {
		capabilities := thing.Capabilities.Names()
		aliases := append([]string{}, thing.Aliases...)
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\n", thing.Name, joinOrDash(aliases), thing.Location, joinOrDash(capabilities), thing.Protect)
		value[index] = jsonThing{
			Name: thing.Name, Aliases: aliases, Location: thing.Location,
			Capabilities: capabilities, Protect: string(thing.Protect), Description: thing.Description,
		}
	}
	return a.printTable(writer, &text, value)
}

func (a *app) cmdGroups(words []string) int {
	cfg, err := a.loadConfig()
	if err != nil {
		return reportError(a.env, err)
	}
	if len(words) > 1 {
		return reportError(a.env, fmt.Errorf("%w: groups takes at most one group name", errUsage))
	}
	if len(words) == 1 {
		return a.printGroupDetail(cfg, words[0])
	}
	names := sortedKeys(cfg.Groups)
	var text strings.Builder
	writer := newColumnWriter(&text)
	value := make([]jsonGroupSummary, len(names))
	for index, name := range names {
		members := cfg.FlattenGroup(name)
		actions := sortedKeys(cfg.Groups[name].Actions)
		fmt.Fprintf(writer, "%s\t%s\t%s\n", name, joinOrDash(members), joinOrDash(actions))
		value[index] = jsonGroupSummary{Name: name, Members: members, Actions: actions}
	}
	return a.printTable(writer, &text, value)
}

func (a *app) printGroupDetail(cfg *config.Config, word string) int {
	name := strings.ToLower(word)
	group, found := cfg.Groups[name]
	if !found {
		message := fmt.Sprintf("unknown group %q", word)
		if names := suggest(name, sortedKeys(cfg.Groups)); len(names) > 0 {
			message += "; did you mean: " + strings.Join(names, ", ")
		}
		return reportError(a.env, errors.New(message))
	}
	members := cfg.FlattenGroup(name)
	var text strings.Builder
	fmt.Fprintf(&text, "%s\n", name)
	if group.Description != "" {
		fmt.Fprintf(&text, "%s\n", group.Description)
	}
	fmt.Fprintf(&text, "members: %s\n", joinOrDash(members))
	value := jsonGroupDetail{Name: name, Description: group.Description, Members: members, Actions: []jsonGroupAction{}}
	for _, actionName := range sortedKeys(group.Actions) {
		fmt.Fprintf(&text, "\n%s:\n", actionName)
		writer := newColumnWriter(&text)
		action := jsonGroupAction{Name: actionName, Steps: []jsonGroupStep{}}
		for index, step := range group.Actions[actionName].Steps {
			line := fmt.Sprintf("  %d\t%s\t%s", index+1, step.Target, step.Action)
			entry := jsonGroupStep{Step: index + 1, Target: step.Target, Action: step.Action, StopOnError: step.StopOnError}
			if step.Delay > 0 {
				line += "\tdelay " + step.Delay.String()
				entry.Delay = step.Delay.String()
			}
			if step.StopOnError {
				line += "\tstop-on-error"
			}
			fmt.Fprintln(writer, line)
			action.Steps = append(action.Steps, entry)
		}
		if err := writer.Flush(); err != nil {
			panic(err)
		}
		value.Actions = append(value.Actions, action)
	}
	if err := a.printer.Query(text.String(), value); err != nil {
		return reportError(a.env, err)
	}
	return ExitOK
}

func (a *app) cmdColors() int {
	manager, err := a.loadManager()
	if err != nil {
		return reportError(a.env, err)
	}
	colors := manager.Vocabulary().Colors
	var text strings.Builder
	writer := newColumnWriter(&text)
	value := make([]jsonColor, 0, len(colors))
	for _, name := range sortedKeys(colors) {
		rendered := colors[name].String()
		fmt.Fprintf(writer, "%s\t%s\n", name, rendered)
		value = append(value, jsonColor{Name: name, Value: rendered})
	}
	return a.printTable(writer, &text, value)
}

func (a *app) cmdLevels() int {
	manager, err := a.loadManager()
	if err != nil {
		return reportError(a.env, err)
	}
	levels := manager.Vocabulary().Levels
	names := sortedKeys(levels)
	sort.SliceStable(names, func(i, j int) bool { return levels[names[i]] < levels[names[j]] })
	var text strings.Builder
	writer := newColumnWriter(&text)
	value := make([]jsonLevel, 0, len(names))
	for _, name := range names {
		fmt.Fprintf(writer, "%s\t%d%%\n", name, levels[name])
		value = append(value, jsonLevel{Name: name, Percent: levels[name]})
	}
	return a.printTable(writer, &text, value)
}

// cmdConfigValidate runs structural and semantic validation. Both happen
// inside loadManager, before any network access.
func (a *app) cmdConfigValidate() int {
	validation := jsonValidation{Warnings: []string{}, Errors: []string{}}
	manager, err := a.loadManager()
	if err != nil {
		validation.Errors = append(validation.Errors, err.Error())
		fmt.Fprintf(a.env.Stderr, "pctl: %v\n", err)
		if a.printer.format == formatJSON {
			if printErr := a.printer.Query("", validation); printErr != nil {
				return reportError(a.env, printErr)
			}
		}
		return ExitUsage
	}
	for _, variable := range manager.UnsetCredentials() {
		warning := fmt.Sprintf("environment variable %s named in config is unset or empty", variable)
		validation.Warnings = append(validation.Warnings, warning)
		fmt.Fprintf(a.env.Stderr, "warning: %s\n", warning)
	}
	validation.OK = true
	if err := a.printer.Query("ok\n", validation); err != nil {
		return reportError(a.env, err)
	}
	return ExitOK
}

// printTable flushes a tabwriter that writes into text and prints the result
// as a query. An empty table prints nothing in text mode.
func (a *app) printTable(writer interface{ Flush() error }, text *strings.Builder, value any) int {
	// A tabwriter over a strings.Builder cannot fail to write.
	if err := writer.Flush(); err != nil {
		panic(err)
	}
	if err := a.printer.Query(text.String(), value); err != nil {
		return reportError(a.env, err)
	}
	return ExitOK
}

func joinOrDash(values []string) string {
	if len(values) == 0 {
		return emptyColumn
	}
	return strings.Join(values, ",")
}
