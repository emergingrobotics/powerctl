package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
)

// runGroupAction runs a group's named action: plan, authorize once for the
// whole sequence, then run the steps in order.
func (a *app) runGroupAction(ctx context.Context, manager *powerctl.Manager, group, action string) int {
	plan, err := manager.PlanGroupAction(group, action)
	if err != nil {
		return reportError(a.env, err)
	}
	if a.options.DryRun {
		if err := a.printer.sequenceDryRun(plan); err != nil {
			return reportError(a.env, err)
		}
		return ExitOK
	}

	authorization, err := a.authorizeSequence(ctx, plan)
	if err != nil {
		return reportError(a.env, err)
	}
	report, err := manager.RunSequence(ctx, plan, authorization.Authorization)
	var refused *powerctl.RefusedError
	if errors.As(err, &refused) {
		a.explainSequenceRefusal(refused.Steps, authorization.prompted && !authorization.Confirmed)
		return ExitRefused
	}
	if err != nil {
		return reportError(a.env, err)
	}
	if err := a.printer.sequence(report); err != nil {
		return reportError(a.env, err)
	}
	return report.ExitCode()
}

// authorizeSequence is authorize for a whole sequence. A sequence never stops
// half-way for protection, so a step only --force can authorize makes the
// whole thing unpromptable rather than asking about the rest.
func (a *app) authorizeSequence(ctx context.Context, plan *powerctl.SequencePlan) (consent, error) {
	if a.options.Force {
		return consent{Authorization: powerctl.Authorization{Force: true}}, nil
	}
	var lines []string
	for _, step := range plan.Protected {
		if step.Thing.Protect != config.ProtectConfirm {
			return consent{}, nil
		}
		lines = append(lines, describeProtectedStep(step))
	}
	if len(lines) == 0 || !a.env.IsTerminal() {
		return consent{}, nil
	}
	confirmed, err := confirm(ctx, a.env, confirmationPrompt(lines))
	if err != nil {
		return consent{}, err
	}
	return consent{Authorization: powerctl.Authorization{Confirmed: confirmed}, prompted: true}, nil
}

func describeProtectedStep(step powerctl.ProtectedStep) string {
	return fmt.Sprintf("step %d  %s  %s", step.Index, step.Thing.Name, step.Operation)
}

// explainSequenceRefusal names the protected steps. A prompt is only shown
// when every protected step is confirm-mode, so a refusal after one means the
// user said no, and --force is not worth suggesting.
func (a *app) explainSequenceRefusal(steps []powerctl.ProtectedStep, declined bool) {
	reason := "refused"
	if declined {
		reason = "not confirmed"
	}
	fmt.Fprintf(a.env.Stderr, "pctl: %s, nothing was run. Protected steps:\n", reason)
	for _, step := range steps {
		fmt.Fprintf(a.env.Stderr, "  %s\n", describeProtectedStep(step))
	}
	if !declined {
		fmt.Fprintln(a.env.Stderr, "pctl: use --force to override")
	}
}

type jsonStep struct {
	Step    int          `json:"step"`
	Target  string       `json:"target"`
	Action  string       `json:"action"`
	Delay   string       `json:"delay"`
	Status  string       `json:"status"`
	Results []jsonResult `json:"results"`
}

type jsonSequenceReport struct {
	Group    string     `json:"group"`
	Action   string     `json:"action"`
	Steps    []jsonStep `json:"steps"`
	ExitCode int        `json:"exit_code"`
}

// sequence prints the outcome of a group action step by step; --quiet
// suppresses all of it but the steps and results that did not succeed.
func (p *printer) sequence(r powerctl.SequenceReport) error {
	if p.quiet {
		if r.ExitCode() == powerctl.ExitOK {
			return nil
		}
		text, value := renderSequence(unsuccessfulSteps(r))
		return p.Failures(text, value)
	}
	text, value := renderSequence(r)
	return p.Result(text, value)
}

// unsuccessfulSteps keeps the steps that are not ok, each with only its
// results that are not ok.
func unsuccessfulSteps(r powerctl.SequenceReport) powerctl.SequenceReport {
	kept := powerctl.SequenceReport{Group: r.Group, Action: r.Action}
	for _, step := range r.Steps {
		if step.Status == powerctl.StatusOK {
			continue
		}
		filtered := step
		filtered.Results = nil
		for _, result := range step.Results {
			if result.Status != powerctl.StatusOK {
				filtered.Results = append(filtered.Results, result)
			}
		}
		kept.Steps = append(kept.Steps, filtered)
	}
	return kept
}

func renderSequence(r powerctl.SequenceReport) (string, jsonSequenceReport) {
	var text strings.Builder
	// One writer for all steps keeps the columns aligned down the whole report.
	writer := newColumnWriter(&text)
	value := jsonSequenceReport{Group: r.Group, Action: r.Action, Steps: make([]jsonStep, len(r.Steps)), ExitCode: r.ExitCode()}
	for index, step := range r.Steps {
		entries := make([]jsonResult, len(step.Results))
		for position, result := range step.Results {
			cells := []string{result.Thing, resultDetail(result), "ok"}
			entries[position] = jsonResult{Thing: result.Thing, Location: result.Location, Operation: result.Operation, Status: string(result.Status)}
			if result.Status != powerctl.StatusOK {
				message := strings.ReplaceAll(fmt.Sprint(result.Err), "\n", "; ")
				cells[2] = fmt.Sprintf("%s: %s", result.Status, message)
				entries[position].Error = message
			}
			if result.State != nil {
				entries[position].State = toJSONState(*result.State)
			}
			writeStepLine(writer, step, position, cells)
		}
		if len(step.Results) == 0 {
			writeStepLine(writer, step, 0, []string{step.Target, step.Action, string(step.Status)})
		}
		value.Steps[index] = jsonStep{Step: step.Index, Target: step.Target, Action: step.Action, Delay: step.Delay.String(), Status: string(step.Status), Results: entries}
	}
	// A tabwriter over a strings.Builder cannot fail to write.
	if err := writer.Flush(); err != nil {
		panic(err)
	}
	return text.String(), value
}

// writeStepLine puts "step N" and the delay on a step's first line only.
func writeStepLine(writer io.Writer, step powerctl.StepReport, position int, cells []string) {
	prefix, suffix := "", ""
	if position == 0 {
		prefix = fmt.Sprintf("step %d", step.Index)
		if step.Delay > 0 {
			suffix = fmt.Sprintf("\t(after %s)", step.Delay)
		}
	}
	fmt.Fprintf(writer, "%s\t%s%s\n", prefix, strings.Join(cells, "\t"), suffix)
}

// sequenceDryRun prints the steps a plan would run. --quiet does not suppress
// it, because printing them is the whole point of --dry-run.
func (p *printer) sequenceDryRun(plan *powerctl.SequencePlan) error {
	var text strings.Builder
	writer := newColumnWriter(&text)
	value := jsonSequenceReport{Group: plan.Group, Action: plan.Action, Steps: make([]jsonStep, len(plan.Steps))}
	for index, step := range plan.Steps {
		line := fmt.Sprintf("step %d\twould %s\t%s", index+1, step.Action, step.Target)
		if step.Delay > 0 {
			line += fmt.Sprintf("\t(after %s)", step.Delay)
		}
		fmt.Fprintln(writer, line)
		value.Steps[index] = jsonStep{Step: index + 1, Target: step.Target, Action: step.Action, Delay: step.Delay.String(), Status: statusPlanned, Results: []jsonResult{}}
	}
	if err := writer.Flush(); err != nil {
		panic(err)
	}
	return p.Query(text.String(), value)
}
