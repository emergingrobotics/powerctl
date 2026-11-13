package config

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// ReservedCommandNames may not be used as thing, alias or group names, so
// that "pctl <word>" is never ambiguous with a command.
var ReservedCommandNames = []string{"list", "status", "groups", "colors", "levels", "config", "probe", "help", "version", "completion"}

// BuiltinActionNames may not be used as group action names.
var BuiltinActionNames = []string{"on", "off", "toggle", "cycle", "status", "brightness", "color"}

// TargetKind says what a resolved name refers to.
type TargetKind int

const (
	TargetThing TargetKind = iota
	TargetGroup
)

// Target is a resolved thing or group name.
type Target struct {
	Name string
	Kind TargetKind
}

// Resolve lowercases name and maps an alias to its thing.
func (c *Config) Resolve(name string) (Target, error) {
	name = strings.ToLower(name)
	if _, found := c.Things[name]; found {
		return Target{Name: name, Kind: TargetThing}, nil
	}
	if _, found := c.Groups[name]; found {
		return Target{Name: name, Kind: TargetGroup}, nil
	}
	for _, thingName := range c.sortedThingNames() {
		if slices.Contains(c.Things[thingName].Aliases, name) {
			return Target{Name: thingName, Kind: TargetThing}, nil
		}
	}
	return Target{}, &UnknownNameError{Name: name}
}

// UnknownNameError is Resolve's failure: the name is no thing, alias or group.
type UnknownNameError struct{ Name string }

func (e *UnknownNameError) Error() string { return fmt.Sprintf("unknown name %q", e.Name) }

// FlattenGroup returns the sorted, unique thing names under a group.
// Unresolvable members are skipped and cycles are cut, because Validate is
// the place that reports them.
func (c *Config) FlattenGroup(name string) []string {
	things := map[string]bool{}
	c.walkGroup(strings.ToLower(name), map[string]bool{}, func(target Target) {
		if target.Kind == TargetThing {
			things[target.Name] = true
		}
	})
	flattened := make([]string, 0, len(things))
	for thing := range things {
		flattened = append(flattened, thing)
	}
	sort.Strings(flattened)
	return flattened
}

// Contains is true when target is a direct or nested member of group. The
// target may be a thing, an alias or a group.
func (c *Config) Contains(group, target string) bool {
	wanted, err := c.Resolve(target)
	if err != nil {
		return false
	}
	found := false
	c.walkGroup(strings.ToLower(group), map[string]bool{}, func(member Target) {
		if member == wanted {
			found = true
		}
	})
	return found
}

// walkGroup visits every resolvable descendant of a group once.
func (c *Config) walkGroup(name string, visited map[string]bool, visit func(Target)) {
	if visited[name] {
		return
	}
	visited[name] = true
	for _, member := range c.Groups[name].Members {
		target, err := c.Resolve(member)
		if err != nil {
			continue
		}
		visit(target)
		if target.Kind == TargetGroup {
			c.walkGroup(target.Name, visited, visit)
		}
	}
}

func (c *Config) sortedThingNames() []string {
	names := make([]string, 0, len(c.Things))
	for name := range c.Things {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (c *Config) sortedGroupNames() []string {
	names := make([]string, 0, len(c.Groups))
	for name := range c.Groups {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Validate checks names, references, cycles and group actions, returning
// every problem joined. It does no semantic checking of channels,
// capabilities, colors, levels or step actions; powerctl.New does that.
func Validate(cfg *Config) error {
	var problems []error
	problems = append(problems, validateThings(cfg)...)
	problems = append(problems, validateNamespace(cfg)...)
	problems = append(problems, validateGroups(cfg)...)
	problems = append(problems, validateGroupCycles(cfg)...)
	return errors.Join(problems...)
}

func validateThings(cfg *Config) []error {
	var problems []error
	for _, name := range cfg.sortedThingNames() {
		thing := cfg.Things[name]
		if _, found := cfg.Controllers[thing.Controller]; !found {
			problems = append(problems, fmt.Errorf("config: thing %q: unknown controller %q", name, thing.Controller))
		}
	}
	return problems
}

// validateNamespace enforces that things, aliases and groups share one
// namespace and avoid reserved command names.
func validateNamespace(cfg *Config) []error {
	var problems []error
	owners := map[string]string{}
	claim := func(name, owner string) {
		if err := checkName(owner, name); err != nil {
			problems = append(problems, err)
			return
		}
		if slices.Contains(ReservedCommandNames, name) {
			problems = append(problems, fmt.Errorf("config: %s %q is reserved", owner, name))
			return
		}
		if previous, used := owners[name]; used {
			problems = append(problems, fmt.Errorf("config: %s %q is already used by %s", owner, name, previous))
			return
		}
		owners[name] = owner
	}

	for _, name := range cfg.sortedThingNames() {
		claim(name, "thing")
		owners[name] = fmt.Sprintf("thing %q", name)
	}
	for _, name := range cfg.sortedThingNames() {
		for _, alias := range cfg.Things[name].Aliases {
			claim(alias, fmt.Sprintf("alias of %q", name))
		}
	}
	for _, name := range cfg.sortedGroupNames() {
		claim(name, "group")
	}
	return problems
}

func validateGroups(cfg *Config) []error {
	var problems []error
	for _, name := range cfg.sortedGroupNames() {
		group := cfg.Groups[name]
		for _, member := range group.Members {
			if err := checkName(fmt.Sprintf("member of group %q", name), member); err != nil {
				problems = append(problems, err)
				continue
			}
			if _, err := cfg.Resolve(member); err != nil {
				problems = append(problems, fmt.Errorf("config: group %q: unknown member %q", name, member))
			}
		}
		problems = append(problems, validateGroupActions(cfg, group)...)
	}
	return problems
}

func validateGroupActions(cfg *Config, group Group) []error {
	var problems []error
	actionNames := make([]string, 0, len(group.Actions))
	for actionName := range group.Actions {
		actionNames = append(actionNames, actionName)
	}
	sort.Strings(actionNames)

	for _, actionName := range actionNames {
		where := fmt.Sprintf("config: group %q action %q", group.Name, actionName)
		switch {
		case slices.Contains(BuiltinActionNames, actionName):
			problems = append(problems, fmt.Errorf("%s collides with a built-in action", where))
		case hasKey(cfg.Colors, actionName):
			problems = append(problems, fmt.Errorf("%s collides with a color name", where))
		case hasKey(cfg.Levels, actionName):
			problems = append(problems, fmt.Errorf("%s collides with a level name", where))
		}
		for index, step := range group.Actions[actionName].Steps {
			stepWhere := fmt.Sprintf("%s step %d", where, index+1)
			if err := checkName(stepWhere+" target", step.Target); err != nil {
				problems = append(problems, err)
				continue
			}
			if _, err := cfg.Resolve(step.Target); err != nil {
				problems = append(problems, fmt.Errorf("%s: unknown target %q", stepWhere, step.Target))
				continue
			}
			if !cfg.Contains(group.Name, step.Target) {
				problems = append(problems, fmt.Errorf("%s: target %q is not a member of group %q", stepWhere, step.Target, group.Name))
			}
		}
	}
	return problems
}

func hasKey[V any](entries map[string]V, key string) bool {
	_, found := entries[key]
	return found
}

// validateGroupCycles reports each cycle once, found by depth-first search
// over groups in sorted order so the output is deterministic.
func validateGroupCycles(cfg *Config) []error {
	const (
		unvisited = iota
		inProgress
		done
	)
	var problems []error
	state := map[string]int{}
	var path []string

	var visit func(name string)
	visit = func(name string) {
		state[name] = inProgress
		path = append(path, name)
		for _, member := range cfg.Groups[name].Members {
			target, err := cfg.Resolve(member)
			if err != nil || target.Kind != TargetGroup {
				continue
			}
			switch state[target.Name] {
			case unvisited:
				visit(target.Name)
			case inProgress:
				start := slices.Index(path, target.Name)
				cycle := append(slices.Clone(path[start:]), target.Name)
				problems = append(problems, fmt.Errorf("config: group cycle: %s", strings.Join(cycle, " -> ")))
			}
		}
		path = path[:len(path)-1]
		state[name] = done
	}
	for _, name := range cfg.sortedGroupNames() {
		if state[name] == unvisited {
			visit(name)
		}
	}
	return problems
}
