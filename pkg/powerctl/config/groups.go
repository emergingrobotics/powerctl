package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type rawGroupsFile struct {
	Version int                 `yaml:"version"`
	Groups  map[string]rawGroup `yaml:"groups"`
}

// rawGroup accepts a sequence (short form) or a mapping (long form).
type rawGroup struct {
	Description string               `yaml:"description"`
	Members     []string             `yaml:"members"`
	Actions     map[string][]rawStep `yaml:"actions"`
}

type rawStep struct {
	Target      string `yaml:"target"`
	Action      string `yaml:"action"`
	Delay       string `yaml:"delay"`
	StopOnError bool   `yaml:"stop_on_error"`
}

func (group *rawGroup) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.SequenceNode:
		return node.Decode(&group.Members)
	case yaml.MappingNode:
		// Node.Decode drops the parent's KnownFields setting, so the long
		// form is re-decoded strictly to keep unknown keys an error.
		return decodeStrictNode(node, (*longRawGroup)(group))
	}
	return errors.New("group must be a list of members or a mapping with description, members and actions")
}

// longRawGroup has no UnmarshalYAML method, which avoids infinite recursion.
type longRawGroup rawGroup

func decodeStrictNode(node *yaml.Node, target any) error {
	encoded, err := yaml.Marshal(node)
	if err != nil {
		return err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(encoded))
	decoder.KnownFields(true)
	return decoder.Decode(target)
}

// ParseGroups decodes and structurally validates a groups file. Names,
// members, step targets and step actions are lowercased. References to things
// are checked later, against the main config.
func ParseGroups(data []byte) (map[string]Group, error) {
	var raw rawGroupsFile
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("groups: %w", err)
	}
	if raw.Version != supportedVersion {
		return nil, fmt.Errorf("groups: missing or unsupported version %d, want %d", raw.Version, supportedVersion)
	}

	original, names, err := lowercaseKeys("group", raw.Groups)
	if err != nil {
		return nil, err
	}
	groups := make(map[string]Group, len(names))
	for _, name := range names {
		group, err := buildGroup(name, raw.Groups[original[name]])
		if err != nil {
			return nil, err
		}
		groups[name] = group
	}
	return groups, nil
}

func buildGroup(name string, raw rawGroup) (Group, error) {
	group := Group{
		Name:        name,
		Description: raw.Description,
		Members:     make([]string, 0, len(raw.Members)),
		Actions:     map[string]GroupAction{},
	}
	for _, member := range raw.Members {
		group.Members = append(group.Members, strings.ToLower(member))
	}
	original, actionNames, err := lowercaseKeys(fmt.Sprintf("action of group %q", name), raw.Actions)
	if err != nil {
		return Group{}, err
	}
	for _, actionName := range actionNames {
		steps, err := buildSteps(name, actionName, raw.Actions[original[actionName]])
		if err != nil {
			return Group{}, err
		}
		group.Actions[actionName] = GroupAction{Name: actionName, Steps: steps}
	}
	return group, nil
}

func buildSteps(groupName, actionName string, raws []rawStep) ([]Step, error) {
	steps := make([]Step, 0, len(raws))
	for index, raw := range raws {
		where := fmt.Sprintf("groups: %q action %q step %d", groupName, actionName, index+1)
		if raw.Target == "" {
			return nil, fmt.Errorf("%s: missing target", where)
		}
		if strings.TrimSpace(raw.Action) == "" {
			return nil, fmt.Errorf("%s: missing action", where)
		}
		var delay time.Duration
		if raw.Delay != "" {
			parsed, err := time.ParseDuration(raw.Delay)
			if err != nil || parsed < 0 {
				return nil, fmt.Errorf("%s: delay %q is not a non-negative duration", where, raw.Delay)
			}
			delay = parsed
		}
		steps = append(steps, Step{
			Target:      strings.ToLower(raw.Target),
			Action:      strings.ToLower(strings.TrimSpace(raw.Action)),
			Delay:       delay,
			StopOnError: raw.StopOnError,
		})
	}
	return steps, nil
}
