package powerctl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type ResultStatus string

const (
	StatusOK      ResultStatus = "ok"
	StatusFailed  ResultStatus = "failed"
	StatusRefused ResultStatus = "refused"
	StatusSkipped ResultStatus = "skipped"
)

// Process exit codes for a Report. Code 1, a usage or config error, is the
// caller's to return because no Report exists in that case.
const (
	ExitOK      = 0
	ExitFailure = 2
	ExitRefused = 3
)

// minBatchSize is the smallest number of same-direction power operations on
// one controller that is worth a single batched call.
const minBatchSize = 2

// Result is the outcome of one operation. State is set only for status.
type Result struct {
	Thing, Location, Operation string
	Status                     ResultStatus
	Err                        error
	State                      *State
}

// Report holds one Result per planned operation, in plan order.
type Report struct {
	Results []Result
}

// ExitCode is ExitFailure if anything failed or was skipped, ExitRefused if
// something was refused and nothing failed, and ExitOK otherwise. A skipped
// operation counts as a failure because the requested change did not happen.
func (r Report) ExitCode() int {
	refused := false
	for _, result := range r.Results {
		switch result.Status {
		case StatusFailed, StatusSkipped:
			return ExitFailure
		case StatusRefused:
			refused = true
		}
	}
	if refused {
		return ExitRefused
	}
	return ExitOK
}

// Do plans with device state read, then executes. Planning errors are
// returned unchanged and nothing runs.
func (m *Manager) Do(ctx context.Context, target string, action Action, auth Authorization) (Report, error) {
	plan, err := m.Plan(ctx, target, action, PlanOptions{ReadState: true})
	if err != nil {
		return Report{}, err
	}
	return m.Execute(ctx, plan, auth), nil
}

// Status reads the state of every thing in targets, or of every configured
// thing when targets is empty. A thing named by several targets is read once.
func (m *Manager) Status(ctx context.Context, targets ...string) (Report, error) {
	plan := &Plan{Target: strings.Join(targets, " "), Action: Status()}
	if len(targets) == 0 {
		plan.Operations = uniformOperations(m.Things(), OpStatus)
	}
	seen := map[string]bool{}
	for _, target := range targets {
		targetPlan, err := m.Plan(ctx, target, Status(), PlanOptions{})
		if err != nil {
			return Report{}, err
		}
		for _, operation := range targetPlan.Operations {
			if seen[operation.Thing.Name] {
				continue
			}
			seen[operation.Thing.Name] = true
			plan.Operations = append(plan.Operations, operation)
		}
	}
	return m.Execute(ctx, plan, Authorization{}), nil
}

// Execute runs the plan. Operations on one controller run one at a time under
// that controller's lock; controllers run in parallel, at most m.concurrency at
// once. It panics on an unresolved toggle or relative level, because only a
// plan built with ReadState may be executed.
func (m *Manager) Execute(ctx context.Context, plan *Plan, auth Authorization) Report {
	requireResolved(plan.Operations)

	results := make([]Result, len(plan.Operations))
	units := map[string][]int{}
	var controllerOrder []string
	for index, operation := range plan.Operations {
		results[index] = Result{
			Thing:     operation.Thing.Name,
			Location:  operation.Thing.Location,
			Operation: operation.String(),
		}
		switch {
		case operation.Err != nil:
			results[index].Status = StatusFailed
			results[index].Err = operation.Err
		case operation.NeedsAuthorization && !auth.Allows(operation.Thing.Protect):
			results[index].Status = StatusRefused
			results[index].Err = fmt.Errorf("%s is protected (%s) and %s was not authorized", operation.Thing.Name, operation.Thing.Protect, operation)
		default:
			controller := operation.Thing.Controller
			if _, known := units[controller]; !known {
				controllerOrder = append(controllerOrder, controller)
			}
			units[controller] = append(units[controller], index)
		}
	}

	slots := make(chan struct{}, m.concurrency)
	var group sync.WaitGroup
	for _, controller := range controllerOrder {
		group.Add(1)
		go func() {
			defer group.Done()
			indexes := units[controller]
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				markSkipped(results, indexes, ctx.Err())
				return
			}
			defer func() { <-slots }()
			m.runUnit(ctx, controller, plan.Operations, indexes, results)
		}()
	}
	group.Wait()
	return Report{Results: results}
}

func requireResolved(operations []Operation) {
	for _, operation := range operations {
		if operation.Err != nil {
			continue
		}
		if operation.Kind == OpToggle {
			panic(fmt.Sprintf("powerctl: Execute given an unresolved toggle for %q", operation.Thing.Name))
		}
		if operation.Kind == OpSet && operation.Setting.Level != nil && operation.Setting.Level.Relative {
			panic(fmt.Sprintf("powerctl: Execute given a relative level for %q", operation.Thing.Name))
		}
	}
}

func markSkipped(results []Result, indexes []int, cause error) {
	for _, index := range indexes {
		results[index].Status = StatusSkipped
		results[index].Err = cause
	}
}

func setOutcome(result *Result, err error) {
	if err != nil {
		result.Status = StatusFailed
		result.Err = err
		return
	}
	result.Status = StatusOK
}

// runUnit holds the controller lock for the whole unit so that operations from
// concurrent Execute calls do not interleave on one device either.
func (m *Manager) runUnit(ctx context.Context, controllerName string, operations []Operation, indexes []int, results []Result) {
	lock := m.controllerLocks[controllerName]
	lock.Lock()
	defer lock.Unlock()

	if err := ctx.Err(); err != nil {
		markSkipped(results, indexes, err)
		return
	}
	controller, err := m.openController(controllerName)
	if err != nil {
		for _, index := range indexes {
			setOutcome(&results[index], err)
		}
		return
	}

	batcher, batches := planBatches(controller, operations, indexes)
	for _, index := range indexes {
		members, batched := batches[operations[index].Kind]
		if batched && members[0] != index {
			continue
		}
		if !batched {
			members = []int{index}
		}
		if err := ctx.Err(); err != nil {
			markSkipped(results, members, err)
			continue
		}
		if batched {
			m.runBatch(ctx, batcher, operations, members, results)
			continue
		}
		state, err := m.runOperation(ctx, controller, operations[index])
		setOutcome(&results[index], err)
		results[index].State = state
	}
}

// planBatches groups on and off operations by direction when the controller
// can switch several channels in one call.
func planBatches(controller Controller, operations []Operation, indexes []int) (PowerBatcher, map[OpKind][]int) {
	batcher, canBatch := controller.(PowerBatcher)
	if !canBatch {
		return nil, nil
	}
	batches := map[OpKind][]int{}
	for _, index := range indexes {
		kind := operations[index].Kind
		if kind == OpOn || kind == OpOff {
			batches[kind] = append(batches[kind], index)
		}
	}
	for kind, members := range batches {
		if len(members) < minBatchSize {
			delete(batches, kind)
		}
	}
	return batcher, batches
}

// runBatch panics if the driver omits a requested channel from its result,
// because the PowerBatcher contract requires an entry for every channel.
func (m *Manager) runBatch(ctx context.Context, batcher PowerBatcher, operations []Operation, members []int, results []Result) {
	channels := make([]string, len(members))
	for position, index := range members {
		channels[position] = operations[index].Thing.Channel
	}
	on := operations[members[0]].Kind == OpOn
	callContext, cancel := context.WithTimeout(ctx, m.timeoutFor(operations[members[0]].Thing.Controller))
	defer cancel()
	outcomes := batcher.SetPowerMany(callContext, channels, on)
	for _, index := range members {
		channel := operations[index].Thing.Channel
		err, present := outcomes[channel]
		if !present {
			panic(fmt.Sprintf("powerctl: SetPowerMany returned no result for channel %q of %q", channel, operations[index].Thing.Controller))
		}
		setOutcome(&results[index], err)
	}
}

func (m *Manager) runOperation(ctx context.Context, controller Controller, operation Operation) (*State, error) {
	endpoint, err := controller.Endpoint(operation.Thing.Channel)
	if err != nil {
		return nil, err
	}
	timeout := m.timeoutFor(operation.Thing.Controller)
	switch operation.Kind {
	case OpStatus:
		var state State
		err := m.call(ctx, timeout, func(callContext context.Context) error {
			var readErr error
			state, readErr = endpoint.State(callContext)
			return readErr
		})
		if err != nil {
			return nil, err
		}
		return &state, nil
	case OpOn, OpOff:
		return nil, m.setPower(ctx, endpoint, operation.Kind == OpOn, timeout)
	case OpCycle:
		return nil, m.cycle(ctx, endpoint, operation.OffFor, timeout)
	case OpSet:
		return nil, m.applySetting(ctx, endpoint, operation.Setting, timeout)
	}
	panic(fmt.Sprintf("powerctl: cannot execute OpKind %d", operation.Kind))
}

// call gives each device call its own deadline so one slow call cannot eat
// the budget of the next.
func (m *Manager) call(ctx context.Context, timeout time.Duration, device func(context.Context) error) error {
	callContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return device(callContext)
}

func (m *Manager) setPower(ctx context.Context, endpoint Endpoint, on bool, timeout time.Duration) error {
	return m.call(ctx, timeout, func(callContext context.Context) error { return endpoint.SetPower(callContext, on) })
}

// cycle prefers the device's own cycle, whose deadline includes the off time.
// Otherwise it switches off, waits on the Manager clock, and switches on.
func (m *Manager) cycle(ctx context.Context, endpoint Endpoint, offFor, timeout time.Duration) error {
	if cycler, native := endpoint.(Cycler); native {
		return m.call(ctx, timeout+offFor, func(callContext context.Context) error { return cycler.Cycle(callContext, offFor) })
	}
	if offFor == 0 {
		offFor = DefaultCycleOffTime
	}
	if err := m.setPower(ctx, endpoint, false, timeout); err != nil {
		return fmt.Errorf("cycle off: %w", err)
	}
	if err := m.clock.Sleep(ctx, offFor); err != nil {
		return fmt.Errorf("cycle interrupted while off: %w", err)
	}
	if err := m.setPower(ctx, endpoint, true, timeout); err != nil {
		return fmt.Errorf("cycle on, left off: %w", err)
	}
	return nil
}

// applySetting sets brightness before color, matching the order the user
// reads them in.
func (m *Manager) applySetting(ctx context.Context, endpoint Endpoint, setting Setting, timeout time.Duration) error {
	if level := setting.Level; level != nil {
		dimmer, supported := endpoint.(Dimmer)
		if !supported {
			return errors.New("endpoint does not support brightness")
		}
		if err := m.call(ctx, timeout, func(callContext context.Context) error {
			return dimmer.SetBrightness(callContext, level.Percent)
		}); err != nil {
			return fmt.Errorf("set brightness %s: %w", level, err)
		}
	}
	color := setting.Color
	if color == nil {
		return nil
	}
	if color.RGB != nil {
		colorer, supported := endpoint.(Colorer)
		if !supported {
			return errors.New("endpoint does not support color")
		}
		if err := m.call(ctx, timeout, func(callContext context.Context) error {
			return colorer.SetColor(callContext, *color.RGB)
		}); err != nil {
			return fmt.Errorf("set color %s: %w", color, err)
		}
		return nil
	}
	temperer, supported := endpoint.(ColorTemperer)
	if !supported {
		return errors.New("endpoint does not support color temperature")
	}
	if err := m.call(ctx, timeout, func(callContext context.Context) error {
		return temperer.SetColorTemperature(callContext, *color.Kelvin)
	}); err != nil {
		return fmt.Errorf("set color temperature %s: %w", color, err)
	}
	return nil
}
