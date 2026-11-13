package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// Load reads the main config and the groups file. It performs no network
// access.
func Load(paths Paths) (*Config, error) {
	data, err := os.ReadFile(paths.Config)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	cfg, err := ParseConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", paths.Config, err)
	}

	groupsPath, err := resolveGroupsPath(paths, cfg)
	if err != nil {
		return nil, err
	}
	cfg.Groups = map[string]Group{}
	if groupsPath != "" {
		groupsData, err := os.ReadFile(groupsPath)
		if err != nil {
			return nil, fmt.Errorf("groups: %w", err)
		}
		if cfg.Groups, err = ParseGroups(groupsData); err != nil {
			return nil, fmt.Errorf("%s: %w", groupsPath, err)
		}
	}
	paths.Groups = groupsPath
	cfg.Paths = paths

	if err := Validate(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// resolveGroupsPath returns "" when no groups file applies. Explicit
// choices must exist; the sibling and system defaults are optional.
func resolveGroupsPath(paths Paths, cfg *Config) (string, error) {
	if paths.Groups != "" {
		return requireFile(paths.Groups)
	}
	configDirectory := filepath.Dir(paths.Config)
	if cfg.GroupsFile != "" {
		path := cfg.GroupsFile
		if !filepath.IsAbs(path) {
			path = filepath.Join(configDirectory, path)
		}
		return requireFile(path)
	}
	for _, candidate := range []string{filepath.Join(configDirectory, groupsFileName), paths.SystemGroups} {
		if candidate != "" && regularFileExists(candidate) {
			return candidate, nil
		}
	}
	return "", nil
}

func requireFile(path string) (string, error) {
	if !regularFileExists(path) {
		return "", fmt.Errorf("groups: file %q does not exist", path)
	}
	return path, nil
}

// LoadDefault resolves paths from the real environment and loads them.
func LoadDefault() (*Config, error) {
	locator, err := DefaultLocator()
	if err != nil {
		return nil, err
	}
	paths, err := locator.Resolve("", "")
	if err != nil {
		return nil, err
	}
	return Load(paths)
}
