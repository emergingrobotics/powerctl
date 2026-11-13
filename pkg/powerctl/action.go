package powerctl

import (
	"fmt"
	"strings"
	"time"
)

type ActionKind int

const (
	ActionStatus ActionKind = iota
	ActionOn
	ActionOff
	ActionToggle
	ActionCycle
	ActionSet
)

const (
	wordBrightness = "brightness"
	wordColor      = "color"
	wordCycle      = "cycle"

	explicitFormWordCount  = 2
	maxShorthandValueCount = 2
)

// Action is a requested operation. Level and Color hold the raw words from the
// explicit forms; Values holds shorthand words whose type is only known once a
// Vocabulary classifies them.
type Action struct {
	Kind   ActionKind
	OffFor time.Duration
	Level  string
	Color  string
	Values []string
}

func On() Action     { return Action{Kind: ActionOn} }
func Off() Action    { return Action{Kind: ActionOff} }
func Toggle() Action { return Action{Kind: ActionToggle} }
func Status() Action { return Action{Kind: ActionStatus} }

// Cycle turns a thing off and back on; an offFor of 0 means device-native timing.
func Cycle(offFor time.Duration) Action {
	return Action{Kind: ActionCycle, OffFor: offFor}
}

type SetOption func(*Action)

func WithLevel(word string) SetOption { return func(a *Action) { a.Level = word } }
func WithColor(word string) SetOption { return func(a *Action) { a.Color = word } }

func Set(options ...SetOption) Action {
	action := Action{Kind: ActionSet}
	for _, option := range options {
		option(&action)
	}
	return action
}

// ParseActionWords interprets the words that follow a target on the command line.
func ParseActionWords(words []string) (Action, error) {
	if len(words) == 0 {
		return Status(), nil
	}
	first := strings.ToLower(words[0])
	rest := words[1:]

	switch first {
	case "status", "on", "off", "toggle":
		if len(rest) != 0 {
			return Action{}, fmt.Errorf("%q takes no arguments, got %q", first, rest)
		}
		return map[string]Action{"status": Status(), "on": On(), "off": Off(), "toggle": Toggle()}[first], nil
	case wordCycle:
		return parseCycle(rest)
	case wordBrightness, wordColor:
		if len(rest) != 1 {
			return Action{}, fmt.Errorf("%q needs exactly one value", first)
		}
		if first == wordBrightness {
			return Set(WithLevel(rest[0])), nil
		}
		return Set(WithColor(rest[0])), nil
	}
	if len(words) > maxShorthandValueCount {
		return Action{}, fmt.Errorf("too many words %q: expected an action, or at most one level and one color", words)
	}
	return Action{Kind: ActionSet, Values: append([]string(nil), words...)}, nil
}

func parseCycle(arguments []string) (Action, error) {
	switch len(arguments) {
	case 0:
		return Cycle(0), nil
	case 1:
		offFor, err := time.ParseDuration(arguments[0])
		if err != nil {
			return Action{}, fmt.Errorf("cycle duration %q: %w", arguments[0], err)
		}
		if offFor <= 0 {
			return Action{}, fmt.Errorf("cycle duration %q must be positive", arguments[0])
		}
		return Cycle(offFor), nil
	}
	return Action{}, fmt.Errorf("cycle takes at most one duration, got %q", arguments)
}

// String renders the action in the same words ParseActionWords accepts for the
// shorthand forms, which keeps logs and dry-run output readable.
func (a Action) String() string {
	switch a.Kind {
	case ActionStatus:
		return "status"
	case ActionOn:
		return "on"
	case ActionOff:
		return "off"
	case ActionToggle:
		return "toggle"
	case ActionCycle:
		if a.OffFor == 0 {
			return wordCycle
		}
		return wordCycle + " " + a.OffFor.String()
	case ActionSet:
		var words []string
		for _, word := range append([]string{a.Level, a.Color}, a.Values...) {
			if word != "" {
				words = append(words, word)
			}
		}
		return strings.Join(words, " ")
	}
	panic(fmt.Sprintf("powerctl: unknown ActionKind %d", a.Kind))
}

// Vocabulary maps the user's named colors and levels to values.
type Vocabulary struct {
	Colors map[string]Color
	Levels map[string]int
}

// Color tries the named color first, then the raw value.
func (v Vocabulary) Color(word string) (Color, error) {
	if color, found := v.Colors[strings.ToLower(word)]; found {
		return color, nil
	}
	return ParseColor(word)
}

// Level tries the named level first, then the raw value.
func (v Vocabulary) Level(word string) (Level, error) {
	if percent, found := v.Levels[strings.ToLower(word)]; found {
		return Level{Percent: percent}, nil
	}
	return ParseLevel(word)
}

// Setting is the resolved form of a Set action.
type Setting struct {
	Level *Level
	Color *Color
}

// ResolveSet classifies each shorthand word as a level first, then as a color.
// Explicit brightness and color words are resolved only as their own type.
func (v Vocabulary) ResolveSet(a Action) (Setting, error) {
	var setting Setting

	if a.Level != "" {
		level, err := v.Level(a.Level)
		if err != nil {
			return Setting{}, err
		}
		setting.Level = &level
	}
	if a.Color != "" {
		color, err := v.Color(a.Color)
		if err != nil {
			return Setting{}, err
		}
		setting.Color = &color
	}
	for _, word := range a.Values {
		if level, err := v.Level(word); err == nil {
			if setting.Level != nil {
				return Setting{}, fmt.Errorf("two levels given (%s and %q)", setting.Level, word)
			}
			setting.Level = &level
			continue
		}
		color, err := v.Color(word)
		if err != nil {
			return Setting{}, fmt.Errorf("%q is not a known level or color: %w", word, err)
		}
		if setting.Color != nil {
			return Setting{}, fmt.Errorf("two colors given (%s and %q)", setting.Color, word)
		}
		setting.Color = &color
	}
	if setting.Level == nil && setting.Color == nil {
		return Setting{}, fmt.Errorf("set needs a level or a color")
	}
	return setting, nil
}
