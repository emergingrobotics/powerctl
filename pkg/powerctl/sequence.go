package powerctl

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
)

// ProtectedStep is a step that needs authorization for one protected thing.
// Index is 1-based.
type ProtectedStep struct {
	Index     int
	Thing     Thing
	Operation string
}

// SequencePlan is a named group action with the steps that need authorization
// worked out statically, before anything runs.
type SequencePlan struct {
	Group, Action string
	Steps         []config.Step
	Protected     []ProtectedStep
}

type UnknownGroupActionError struct{ Group, Action string }

func (e *UnknownGroupActionError) Error() string {
	return fmt.Sprintf("group %q has no action %q", e.Group, e.Action)
}

// RefusedError reports a sequence that was not run because protected steps
// lacked authorization.
type RefusedError struct{ Steps []ProtectedStep }

func (e *RefusedError) Error() string {
	descriptions := make([]string, len(e.Steps))
	for position, step := range e.Steps {
		descriptions[position] = fmt.Sprintf("step %d: %s %s (%s)", step.Index, step.Operation, step.Thing.Name, step.Thing.Protect)
	}
	return "sequence refused, protected steps not authorized: " + strings.Join(descriptions, "; ")
}

// StepReport is the outcome of one step. Status is StatusSkipped when the step
// never started, StatusFailed when any of its results did not succeed.
type StepReport struct {
	Index          int
	Target, Action string
	Delay          time.Duration
	Status         ResultStatus
	Results        []Result
}

type SequenceReport struct {
	Group, Action string
	Steps         []StepReport
}

// ExitCode is ExitFailure if any step failed or was skipped, else ExitOK. Steps
// skipped after a stop_on_error failure never change the outcome, because that
// failure already decided it; steps skipped by cancellation count as failure
// because the requested change did not happen.
func (r SequenceReport) ExitCode() int {
	for _, step := range r.Steps {
		if step.Status != StatusOK {
			return ExitFailure
		}
	}
	return ExitOK
}

// PlanGroupAction looks up the action and lists the steps that will need
// authorization. A toggle counts as protected because its direction is only
// known when the step runs. Names are case-insensitive; a group that does not
// exist is an UnknownTargetError, a missing action an UnknownGroupActionError.
func (m *Manager) PlanGroupAction(group, action string) (*SequencePlan, error) {
	group, action = strings.ToLower(group), strings.ToLower(action)
	configured, known := m.cfg.Groups[group]
	if !known {
		return nil, &UnknownTargetError{Name: group}
	}
	groupAction, known := configured.Actions[action]
	if !known {
		return nil, &UnknownGroupActionError{Group: group, Action: action}
	}

	plan := &SequencePlan{Group: group, Action: action, Steps: groupAction.Steps}
	for position, step := range groupAction.Steps {
		parsed, err := ParseActionWords(strings.Fields(step.Action))
		if err != nil {
			panic(fmt.Sprintf("powerctl: step %d of %s %s was validated but does not parse: %v", position+1, group, action, err))
		}
		switch parsed.Kind {
		case ActionOff, ActionCycle, ActionToggle:
		default:
			continue
		}
		resolved, err := m.cfg.Resolve(step.Target)
		if err != nil {
			return nil, &UnknownTargetError{Name: step.Target}
		}
		names := []string{resolved.Name}
		if resolved.Kind == config.TargetGroup {
			names = m.cfg.FlattenGroup(resolved.Name)
		}
		for _, name := range names {
			thing := m.things[name]
			if thing.Protect == config.ProtectNever {
				continue
			}
			plan.Protected = append(plan.Protected, ProtectedStep{Index: position + 1, Thing: thing, Operation: step.Action})
		}
	}
	return plan, nil
}

// Authorized is true when every protected step's thing allows auth.
func (p *SequencePlan) Authorized(auth Authorization) bool {
	for _, step := range p.Protected {
		if !auth.Allows(step.Thing.Protect) {
			return false
		}
	}
	return true
}

// RunSequence runs the steps in order. Nothing runs, and a *RefusedError is
// returned, unless auth covers every protected step. Step failures are in the
// report, not the error.
func (m *Manager) RunSequence(ctx context.Context, plan *SequencePlan, auth Authorization) (SequenceReport, error) {
	if !plan.Authorized(auth) {
		var refused []ProtectedStep
		for _, step := range plan.Protected {
			if !auth.Allows(step.Thing.Protect) {
				refused = append(refused, step)
			}
		}
		return SequenceReport{}, &RefusedError{Steps: refused}
	}

	report := SequenceReport{Group: plan.Group, Action: plan.Action}
	halted := false
	for position, step := range plan.Steps {
		stepReport := StepReport{Index: position + 1, Target: step.Target, Action: step.Action, Delay: step.Delay, Status: StatusSkipped}
		if !halted {
			stepReport = m.runStep(ctx, stepReport, step, auth)
			if stepReport.Status == StatusFailed && step.StopOnError {
				halted = true
			}
		}
		report.Steps = append(report.Steps, stepReport)
	}
	return report, nil
}

func (m *Manager) runStep(ctx context.Context, stepReport StepReport, step config.Step, auth Authorization) StepReport {
	if step.Delay > 0 {
		if err := m.clock.Sleep(ctx, step.Delay); err != nil {
			stepReport.Status = StatusSkipped
			return stepReport
		}
	}
	if err := ctx.Err(); err != nil {
		stepReport.Status = StatusSkipped
		return stepReport
	}

	action, err := ParseActionWords(strings.Fields(step.Action))
	if err != nil {
		panic(fmt.Sprintf("powerctl: step action %q was validated but does not parse: %v", step.Action, err))
	}
	// Do is not reused because a plan error needs a Result to carry its cause.
	plan, err := m.Plan(ctx, step.Target, action, PlanOptions{ReadState: true})
	if err != nil {
		stepReport.Status = StatusFailed
		stepReport.Results = []Result{{Thing: step.Target, Operation: step.Action, Status: StatusFailed, Err: err}}
		return stepReport
	}
	executed := m.Execute(ctx, plan, auth)
	stepReport.Results = executed.Results
	// Refused, failed and skipped results all mean the step did not do its job.
	stepReport.Status = StatusOK
	if executed.ExitCode() != ExitOK {
		stepReport.Status = StatusFailed
	}
	return stepReport
}

// RunGroupAction plans and runs a named group action.
func (m *Manager) RunGroupAction(ctx context.Context, group, action string, auth Authorization) (SequenceReport, error) {
	plan, err := m.PlanGroupAction(group, action)
	if err != nil {
		return SequenceReport{}, err
	}
	return m.RunSequence(ctx, plan, auth)
}
