package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const defaultOutputFormat = "text"

// GlobalOptions are the flags accepted before, between or after the words.
type GlobalOptions struct {
	ConfigPath string
	GroupsPath string
	Output     string
	Force      bool
	DryRun     bool
	Verbose    bool
	Quiet      bool
	Help       bool
	Timeout    time.Duration
}

// A signed number is a level value such as "-10" or "+10%", never a flag.
var signedLevelPattern = regexp.MustCompile(`^[+-][0-9]+%?$`)

// flagSpec describes one global flag. Adding a flag means adding a row.
type flagSpec struct {
	short, long string
	takesValue  bool
	apply       func(options *GlobalOptions, value string) error
}

var flagSpecs = []flagSpec{
	{long: "config", takesValue: true, apply: func(o *GlobalOptions, v string) error { o.ConfigPath = v; return nil }},
	{long: "groups", takesValue: true, apply: func(o *GlobalOptions, v string) error { o.GroupsPath = v; return nil }},
	{short: "o", long: "output", takesValue: true, apply: func(o *GlobalOptions, v string) error { o.Output = v; return nil }},
	{short: "f", long: "force", apply: func(o *GlobalOptions, _ string) error { o.Force = true; return nil }},
	{short: "n", long: "dry-run", apply: func(o *GlobalOptions, _ string) error { o.DryRun = true; return nil }},
	{short: "v", long: "verbose", apply: func(o *GlobalOptions, _ string) error { o.Verbose = true; return nil }},
	{short: "q", long: "quiet", apply: func(o *GlobalOptions, _ string) error { o.Quiet = true; return nil }},
	{short: "t", long: "timeout", takesValue: true, apply: applyTimeout},
	{short: "h", long: "help", apply: func(o *GlobalOptions, _ string) error { o.Help = true; return nil }},
}

func applyTimeout(options *GlobalOptions, value string) error {
	timeout, err := time.ParseDuration(value)
	if err != nil {
		return fmt.Errorf("invalid timeout %q: %w", value, err)
	}
	if timeout <= 0 {
		return fmt.Errorf("invalid timeout %q: must be positive", value)
	}
	options.Timeout = timeout
	return nil
}

func lookupFlag(token string) (flagSpec, string, bool) {
	name, inlineValue, hasInline := strings.Cut(token, "=")
	for _, spec := range flagSpecs {
		if (strings.HasPrefix(name, "--") && name == "--"+spec.long) ||
			(spec.short != "" && !hasInline && name == "-"+spec.short) {
			if hasInline {
				return spec, inlineValue, true
			}
			return spec, "", true
		}
	}
	return flagSpec{}, "", false
}

// parseArgs separates global flags from positional words wherever they appear.
func parseArgs(args []string) (GlobalOptions, []string, error) {
	options := GlobalOptions{Output: defaultOutputFormat}
	words := []string{}
	for index := 0; index < len(args); index++ {
		token := args[index]
		switch {
		case token == "--":
			return options, append(words, args[index+1:]...), nil
		case signedLevelPattern.MatchString(token), !strings.HasPrefix(token, "-"), token == "-":
			words = append(words, token)
			continue
		}

		spec, value, found := lookupFlag(token)
		if !found {
			return GlobalOptions{}, nil, fmt.Errorf("unknown flag %q", token)
		}
		if spec.takesValue && !strings.Contains(token, "=") {
			index++
			if index >= len(args) {
				return GlobalOptions{}, nil, fmt.Errorf("flag %q needs a value", token)
			}
			value = args[index]
		}
		if err := spec.apply(&options, value); err != nil {
			return GlobalOptions{}, nil, err
		}
	}
	return options, words, nil
}
