package powerctl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
)

const (
	minBrightnessPercent = 1
	maxBrightnessPercent = 100
)

type OpKind int

const (
	OpStatus OpKind = iota
	OpOn
	OpOff
	// OpToggle is unresolved: it appears only when state was not read.
	OpToggle
	OpCycle
	OpSet
)

// Operation is the planned work for one thing. Err is a per-thing planning
// failure; it does not stop the other operations.
type Operation struct {
	Thing              Thing
	Kind               OpKind
	OffFor             time.Duration
	Setting            Setting
	NeedsAuthorization bool
	Err                error

	// fromOn marks an OpSet that came from a bare "on" with default_on, so
	// String can say so.
	fromOn bool
}

// String renders the operation, for example off, cycle 10s, 30% 2700K or on 50% 2700K.
func (o Operation) String() string {
	switch o.Kind {
	case OpStatus:
		return "status"
	case OpOn:
		return "on"
	case OpOff:
		return "off"
	case OpToggle:
		return "toggle"
	case OpCycle:
		if o.OffFor == 0 {
			return wordCycle
		}
		return wordCycle + " " + o.OffFor.String()
	case OpSet:
		var words []string
		if o.fromOn {
			words = append(words, "on")
		}
		if o.Setting.Level != nil {
			words = append(words, o.Setting.Level.String())
		}
		if o.Setting.Color != nil {
			words = append(words, o.Setting.Color.String())
		}
		return strings.Join(words, " ")
	}
	panic(fmt.Sprintf("powerctl: unknown OpKind %d", o.Kind))
}

// Plan is a target and action expanded to per-thing operations, sorted by thing name.
type Plan struct {
	Target     string
	Action     Action
	Operations []Operation
}

// NeedsAuthorization returns the operations that require force or confirmation.
func (p *Plan) NeedsAuthorization() []Operation {
	var needing []Operation
	for _, operation := range p.Operations {
		if operation.NeedsAuthorization {
			needing = append(needing, operation)
		}
	}
	return needing
}

type PlanOptions struct {
	// ReadState lets the plan resolve toggles and relative levels by reading devices.
	ReadState bool
}

type UnknownTargetError struct{ Name string }

func (e *UnknownTargetError) Error() string { return fmt.Sprintf("unknown target %q", e.Name) }

// UnsupportedError reports things that lack a capability the action needs.
type UnsupportedError struct {
	Things     []string
	Capability Capability
}

func (e *UnsupportedError) Error() string {
	name := fmt.Sprintf("capability %d", e.Capability)
	for _, entry := range capabilityNames {
		if entry.capability == e.Capability {
			name = entry.name
		}
	}
	return fmt.Sprintf("%s lack the %s capability", strings.Join(e.Things, ", "), name)
}

// Authorization is the consent the caller holds for protected things.
type Authorization struct{ Force, Confirmed bool }

func (a Authorization) Allows(mode config.ProtectMode) bool {
	switch mode {
	case config.ProtectNever:
		return true
	case config.ProtectConfirm:
		return a.Force || a.Confirmed
	case config.ProtectForce:
		return a.Force
	}
	panic(fmt.Sprintf("powerctl: unknown protect mode %q", mode))
}

// Plan expands target and action into operations. Unknown targets and missing
// capabilities are returned as errors before any device is contacted; failures
// reading a device land on that thing's operation.
func (m *Manager) Plan(ctx context.Context, target string, action Action, options PlanOptions) (*Plan, error) {
	resolved, err := m.cfg.Resolve(target)
	if err != nil {
		return nil, &UnknownTargetError{Name: target}
	}
	names := []string{resolved.Name}
	if resolved.Kind == config.TargetGroup {
		names = m.cfg.FlattenGroup(resolved.Name)
	}
	things := make([]Thing, len(names))
	for index, name := range names {
		things[index] = m.things[name]
	}

	plan := &Plan{Target: target, Action: action}
	switch action.Kind {
	case ActionStatus:
		plan.Operations = uniformOperations(things, OpStatus)
	case ActionOff:
		plan.Operations = uniformOperations(things, OpOff)
	case ActionCycle:
		plan.Operations = uniformOperations(things, OpCycle)
		for index := range plan.Operations {
			plan.Operations[index].OffFor = action.OffFor
		}
	case ActionOn:
		plan.Operations = m.planOn(things)
	case ActionToggle:
		plan.Operations = uniformOperations(things, OpToggle)
	case ActionSet:
		setting, err := m.vocabulary.ResolveSet(action)
		if err != nil {
			return nil, err
		}
		if err := requireCapabilities(things, setting); err != nil {
			return nil, err
		}
		plan.Operations = uniformOperations(things, OpSet)
		for index := range plan.Operations {
			plan.Operations[index].Setting = setting
		}
	default:
		panic(fmt.Sprintf("powerctl: unknown ActionKind %d", action.Kind))
	}

	if options.ReadState {
		m.resolveFromState(ctx, plan.Operations)
	}
	for index := range plan.Operations {
		operation := &plan.Operations[index]
		operation.NeedsAuthorization = needsAuthorization(*operation)
	}
	return plan, nil
}

func uniformOperations(things []Thing, kind OpKind) []Operation {
	operations := make([]Operation, len(things))
	for index, thing := range things {
		operations[index] = Operation{Thing: thing, Kind: kind}
	}
	return operations
}

// planOn applies default_on where configured; validation at New guarantees
// that setting resolves and is supported.
func (m *Manager) planOn(things []Thing) []Operation {
	operations := uniformOperations(things, OpOn)
	for index, thing := range things {
		if thing.DefaultOn == nil {
			continue
		}
		setting, err := m.vocabulary.ResolveSet(Set(WithLevel(thing.DefaultOn.Level), WithColor(thing.DefaultOn.Color)))
		if err != nil {
			panic(fmt.Sprintf("powerctl: default_on of %q was validated but does not resolve: %v", thing.Name, err))
		}
		operations[index].Kind = OpSet
		operations[index].Setting = setting
		operations[index].fromOn = true
	}
	return operations
}

func requireCapabilities(things []Thing, setting Setting) error {
	var lacking []string
	check := func(needed Capability, applies bool) *UnsupportedError {
		if !applies {
			return nil
		}
		lacking = nil
		for _, thing := range things {
			if !thing.Capabilities.Has(needed) {
				lacking = append(lacking, thing.Name)
			}
		}
		if len(lacking) == 0 {
			return nil
		}
		return &UnsupportedError{Things: lacking, Capability: needed}
	}
	if unsupported := check(CapBrightness, setting.Level != nil); unsupported != nil {
		return unsupported
	}
	if setting.Color != nil {
		needed := CapColor
		if setting.Color.Kelvin != nil {
			needed = CapColorTemp
		}
		if unsupported := check(needed, true); unsupported != nil {
			return unsupported
		}
	}
	return nil
}

func needsAuthorization(operation Operation) bool {
	if operation.Thing.Protect == config.ProtectNever {
		return false
	}
	switch operation.Kind {
	case OpOff, OpCycle, OpToggle:
		return true
	}
	return false
}

// resolveFromState reads device state, each read under the Manager timeout,
// for toggles and relative levels. Like Execute, it reads one controller's
// things one at a time under that controller's lock, and controllers in
// parallel, at most m.concurrency at once.
func (m *Manager) resolveFromState(ctx context.Context, operations []Operation) {
	var needing []int
	toggling := false
	for index, operation := range operations {
		switch {
		case operation.Kind == OpToggle:
			needing = append(needing, index)
			toggling = true
		case operation.Kind == OpSet && operation.Setting.Level != nil && operation.Setting.Level.Relative:
			needing = append(needing, index)
		}
	}
	if len(needing) == 0 {
		return
	}

	type reading struct {
		state State
		err   error
	}
	readings := make([]reading, len(needing))
	positionsByController := map[string][]int{}
	var controllerOrder []string
	for position, index := range needing {
		controller := operations[index].Thing.Controller
		if _, known := positionsByController[controller]; !known {
			controllerOrder = append(controllerOrder, controller)
		}
		positionsByController[controller] = append(positionsByController[controller], position)
	}
	slots := make(chan struct{}, m.concurrency)
	var group sync.WaitGroup
	for _, controller := range controllerOrder {
		group.Add(1)
		go func() {
			defer group.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			lock := m.controllerLocks[controller]
			lock.Lock()
			defer lock.Unlock()
			for _, position := range positionsByController[controller] {
				readings[position].state, readings[position].err = m.readState(ctx, operations[needing[position]].Thing.Name)
			}
		}()
	}
	group.Wait()

	var toggleStates []reading
	var toggleIndexes []int
	for position, index := range needing {
		operation := &operations[index]
		if operation.Kind == OpToggle {
			toggleStates = append(toggleStates, readings[position])
			toggleIndexes = append(toggleIndexes, index)
			continue
		}
		resolveRelativeLevel(operation, readings[position].state, readings[position].err)
	}
	if toggling {
		resolveToggles(operations, toggleIndexes, toggleStates, func(r reading) (bool, error) { return r.state.On, r.err })
	}
}

func (m *Manager) readState(ctx context.Context, name string) (State, error) {
	thing, err := m.Thing(name)
	if err != nil {
		return State{}, err
	}
	endpoint, err := m.Endpoint(name)
	if err != nil {
		return State{}, err
	}
	readContext, cancel := context.WithTimeout(ctx, m.timeoutFor(thing.Controller))
	defer cancel()
	return endpoint.State(readContext)
}

func resolveRelativeLevel(operation *Operation, state State, readErr error) {
	if readErr != nil {
		operation.Err = fmt.Errorf("read brightness of %s: %w", operation.Thing.Name, readErr)
		return
	}
	if state.Brightness == nil {
		operation.Err = fmt.Errorf("brightness of %s is unknown, cannot apply %s", operation.Thing.Name, operation.Setting.Level)
		return
	}
	percent := min(max(*state.Brightness+operation.Setting.Level.Percent, minBrightnessPercent), maxBrightnessPercent)
	operation.Setting.Level = &Level{Percent: percent}
}

// resolveToggles unifies the group: any member on turns all off; otherwise an
// unknown member fails every operation; otherwise all turn on.
func resolveToggles[T any](operations []Operation, indexes []int, readings []T, read func(T) (bool, error)) {
	anyOn := false
	var unknown []string
	var causes []error
	for position, index := range indexes {
		on, err := read(readings[position])
		switch {
		case err != nil:
			unknown = append(unknown, operations[index].Thing.Name)
			causes = append(causes, fmt.Errorf("%s: %w", operations[index].Thing.Name, err))
		case on:
			anyOn = true
		}
	}
	switch {
	case anyOn:
		setKind(operations, indexes, OpOff)
	case len(unknown) > 0:
		failure := fmt.Errorf("cannot toggle, state unknown for %s: %w", strings.Join(unknown, ", "), errors.Join(causes...))
		for _, index := range indexes {
			operations[index].Err = failure
		}
	default:
		setKind(operations, indexes, OpOn)
	}
}

func setKind(operations []Operation, indexes []int, kind OpKind) {
	for _, index := range indexes {
		operations[index].Kind = kind
	}
}
