package powerctl

import (
	"fmt"
	"strings"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
)

const minLevelPercent = 1

// validateController checks every controller's type and driver-specific fields.
func validateController(m *Manager) []error {
	var problems []error
	for _, name := range sortedKeys(m.cfg.Controllers) {
		spec := m.cfg.Controllers[name]
		driver, found := m.registry.Lookup(spec.Type)
		if !found {
			problems = append(problems, fmt.Errorf("controller %q: unknown type %q", name, spec.Type))
			continue
		}
		if err := driver.ValidateController(spec); err != nil {
			problems = append(problems, err)
		}
	}
	return problems
}

// buildThings normalizes channels, rejects two things on one channel, and
// fills the thing table. Things on controllers that failed validation are
// skipped because their errors are already reported.
func buildThings(m *Manager) []error {
	var problems []error
	type channelKey struct{ controller, channel string }
	owners := map[channelKey]string{}

	for _, name := range sortedKeys(m.cfg.Things) {
		configured := m.cfg.Things[name]
		spec, found := m.cfg.Controllers[configured.Controller]
		if !found {
			continue
		}
		driver, found := m.registry.Lookup(spec.Type)
		if !found || driver.ValidateController(spec) != nil {
			continue
		}
		channel, err := driver.NormalizeChannel(spec, configured.Channel)
		if err != nil {
			problems = append(problems, fmt.Errorf("thing %q: %w", name, err))
			continue
		}
		key := channelKey{configured.Controller, channel}
		if previous, taken := owners[key]; taken {
			problems = append(problems, fmt.Errorf("things %q and %q use the same channel %q of controller %q", previous, name, channel, configured.Controller))
			continue
		}
		owners[key] = name
		m.things[name] = Thing{
			Name:         name,
			Description:  configured.Description,
			Controller:   configured.Controller,
			Channel:      channel,
			Location:     locationOf(spec, channel),
			Aliases:      configured.Aliases,
			Protect:      configured.Protect,
			Capabilities: driver.Capabilities(spec, channel),
			DefaultOn:    configured.DefaultOn,
		}
	}
	return problems
}

func buildVocabulary(cfg *config.Config) (Vocabulary, []error) {
	var problems []error
	vocabulary := Vocabulary{Colors: map[string]Color{}, Levels: map[string]int{}}

	for _, name := range sortedKeys(cfg.Colors) {
		if _, err := ParseColor(name); err == nil {
			problems = append(problems, fmt.Errorf("color name %q looks like a raw value", name))
			continue
		}
		color, err := colorFromSpec(cfg.Colors[name])
		if err != nil {
			problems = append(problems, fmt.Errorf("color %q: %w", name, err))
			continue
		}
		vocabulary.Colors[name] = color
	}
	for _, name := range sortedKeys(cfg.Levels) {
		if _, err := ParseLevel(name); err == nil {
			problems = append(problems, fmt.Errorf("level name %q looks like a raw value", name))
			continue
		}
		percent := cfg.Levels[name]
		if percent < minLevelPercent || percent > maxPercent {
			problems = append(problems, fmt.Errorf("level %q: %d is outside %d-%d", name, percent, minLevelPercent, maxPercent))
			continue
		}
		vocabulary.Levels[name] = percent
	}
	for _, name := range sortedKeys(cfg.Levels) {
		if _, isColor := cfg.Colors[name]; isColor {
			problems = append(problems, fmt.Errorf("%q is named as both a color and a level", name))
		}
	}
	return vocabulary, problems
}

func colorFromSpec(spec config.ColorSpec) (Color, error) {
	switch {
	case spec.RGB != "":
		return rgbColor(spec.RGB)
	case spec.HSB != "":
		return rgbColor(spec.HSB)
	case spec.Kelvin < MinKelvin || spec.Kelvin > MaxKelvin:
		return Color{}, fmt.Errorf("kelvin %d is outside %d-%d", spec.Kelvin, MinKelvin, MaxKelvin)
	}
	kelvin := spec.Kelvin
	return Color{Kelvin: &kelvin}, nil
}

// rgbColor rejects the kelvin form so an rgb: or hsb: key cannot hold one.
func rgbColor(text string) (Color, error) {
	color, err := ParseColor(text)
	if err != nil {
		return Color{}, err
	}
	if color.RGB == nil {
		return Color{}, fmt.Errorf("%q is not an rgb or hsb value", text)
	}
	return color, nil
}

func validateDefaultOn(m *Manager) []error {
	var problems []error
	for _, name := range sortedKeys(m.things) {
		thing := m.things[name]
		if thing.DefaultOn == nil {
			continue
		}
		action := Set(WithLevel(thing.DefaultOn.Level), WithColor(thing.DefaultOn.Color))
		if err := m.checkSet(action, []string{name}); err != nil {
			problems = append(problems, fmt.Errorf("thing %q default_on: %w", name, err))
		}
	}
	return problems
}

func validateGroupSteps(m *Manager) []error {
	var problems []error
	for _, groupName := range sortedKeys(m.cfg.Groups) {
		group := m.cfg.Groups[groupName]
		for _, actionName := range sortedKeys(group.Actions) {
			for index, step := range group.Actions[actionName].Steps {
				where := fmt.Sprintf("group %q action %q step %d", groupName, actionName, index+1)
				if err := m.checkStep(step); err != nil {
					problems = append(problems, fmt.Errorf("%s: %w", where, err))
				}
			}
		}
	}
	return problems
}

func (m *Manager) checkStep(step config.Step) error {
	action, err := ParseActionWords(strings.Fields(step.Action))
	if err != nil {
		return err
	}
	target, err := m.cfg.Resolve(step.Target)
	if err != nil {
		return err
	}
	thingNames := []string{target.Name}
	if target.Kind == config.TargetGroup {
		thingNames = m.cfg.FlattenGroup(target.Name)
	}
	if action.Kind != ActionSet {
		return nil
	}
	return m.checkSet(action, thingNames)
}

// checkSet resolves a Set action and requires every named thing to have the
// capability each part of it needs.
func (m *Manager) checkSet(action Action, thingNames []string) error {
	setting, err := m.vocabulary.ResolveSet(action)
	if err != nil {
		return err
	}
	for _, name := range thingNames {
		thing, found := m.things[name]
		if !found {
			continue
		}
		if setting.Level != nil && !thing.Capabilities.Has(CapBrightness) {
			return fmt.Errorf("thing %q lacks the brightness capability", name)
		}
		if setting.Color != nil {
			needed, label := CapColor, "color"
			if setting.Color.Kelvin != nil {
				needed, label = CapColorTemp, "ct"
			}
			if !thing.Capabilities.Has(needed) {
				return fmt.Errorf("thing %q lacks the %s capability", name, label)
			}
		}
	}
	return nil
}
