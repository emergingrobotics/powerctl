package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	systemConfigDirectory = "/etc/pctl"
	configFileName        = "config.yaml"
	groupsFileName        = "groups.yaml"
	configVariable        = "PCTL_CONFIG"
	groupsVariable        = "PCTL_GROUPS"
	xdgVariable           = "XDG_CONFIG_HOME"
)

// ErrNoConfig is returned when no main config file exists in any location.
var ErrNoConfig = errors.New("no config file found; run `pctl config init` to create one")

// Locator finds config files. Its fields are injectable so tests never touch
// the real process environment or filesystem.
type Locator struct {
	Getenv     func(string) string
	HomeDir    string
	SystemDir  string
	FileExists func(string) bool
}

// DefaultLocator reads the real process environment and filesystem.
func DefaultLocator() (Locator, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Locator{}, fmt.Errorf("config: locate home directory: %w", err)
	}
	return Locator{
		Getenv:     os.Getenv,
		HomeDir:    home,
		SystemDir:  systemConfigDirectory,
		FileExists: regularFileExists,
	}, nil
}

func regularFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// DefaultConfigPath is where "pctl config init" writes the main config.
func (l Locator) DefaultConfigPath() string {
	base := l.Getenv(xdgVariable)
	if base == "" {
		base = filepath.Join(l.HomeDir, ".config")
	}
	return filepath.Join(base, "pctl", configFileName)
}

// InitPaths is where "pctl config init" writes: each file goes to its flag,
// else its environment variable, else the config to DefaultConfigPath and
// the groups file next to the config, where the search finds it.
func (l Locator) InitPaths(configFlag, groupsFlag string) (configPath, groupsPath string) {
	configPath = firstNonEmpty(configFlag, l.Getenv(configVariable), l.DefaultConfigPath())
	groupsPath = firstNonEmpty(groupsFlag, l.Getenv(groupsVariable), filepath.Join(filepath.Dir(configPath), groupsFileName))
	return configPath, groupsPath
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// Resolve applies the main config search order. An explicit path (flag or
// environment) is returned without an existence check so that Load reports
// the missing file by name.
func (l Locator) Resolve(configFlag, groupsFlag string) (Paths, error) {
	paths := Paths{
		Groups:       groupsFlag,
		SystemGroups: filepath.Join(l.SystemDir, groupsFileName),
	}
	if paths.Groups == "" {
		paths.Groups = l.Getenv(groupsVariable)
	}

	switch {
	case configFlag != "":
		paths.Config = configFlag
	case l.Getenv(configVariable) != "":
		paths.Config = l.Getenv(configVariable)
	default:
		for _, candidate := range []string{l.DefaultConfigPath(), filepath.Join(l.SystemDir, configFileName)} {
			if l.FileExists(candidate) {
				paths.Config = candidate
				break
			}
		}
	}
	if paths.Config == "" {
		return Paths{}, ErrNoConfig
	}
	return paths, nil
}
