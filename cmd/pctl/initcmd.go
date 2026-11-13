package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	initDirectoryMode = 0o700
	initFileMode      = 0o600
	groupsFileName    = "groups.yaml"
)

//go:embed templates/config.yaml
var configTemplate string

//go:embed templates/groups.yaml
var groupsTemplate string

// cmdConfigInit writes the starter files. Both paths are checked before
// anything is created, and creation uses O_EXCL so a concurrent init cannot
// be clobbered either.
func (a *app) cmdConfigInit() int {
	configPath, groupsPath := a.locator().InitPaths(a.options.ConfigPath, a.options.GroupsPath)
	siblingGroupsPath := filepath.Join(filepath.Dir(configPath), groupsFileName)

	for _, path := range []string{configPath, groupsPath} {
		if _, err := os.Lstat(path); err == nil {
			return reportError(a.env, fmt.Errorf("%s already exists; refusing to overwrite", path))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return reportError(a.env, err)
		}
	}
	for _, path := range []string{configPath, groupsPath} {
		if err := os.MkdirAll(filepath.Dir(path), initDirectoryMode); err != nil {
			return reportError(a.env, err)
		}
	}

	if err := createExclusive(configPath, configTemplate); err != nil {
		return reportError(a.env, err)
	}
	if err := createExclusive(groupsPath, groupsTemplate); err != nil {
		// Leaving a lone config behind would make the retry refuse to run.
		if removeErr := os.Remove(configPath); removeErr != nil {
			err = errors.Join(err, removeErr)
		}
		return reportError(a.env, err)
	}

	// A groups path from PCTL_GROUPS is found again the same way; one from
	// --groups is not, unless the user repeats the flag or sets the variable.
	if a.options.GroupsPath != "" && groupsPath != siblingGroupsPath {
		fmt.Fprintf(a.env.Stderr, "note: %s is not next to the config; pass --groups %s or set PCTL_GROUPS to use it\n", groupsPath, groupsPath)
	}
	text := fmt.Sprintf("wrote %s\nwrote %s\nedit them for your devices, then run `pctl config validate`\n", configPath, groupsPath)
	if err := a.printer.Query(text, map[string]string{"config": configPath, "groups": groupsPath}); err != nil {
		return reportError(a.env, err)
	}
	return ExitOK
}

func createExclusive(path, content string) (err error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, initFileMode)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			err = errors.Join(err, os.Remove(path))
		}
	}()
	_, err = file.WriteString(content)
	return err
}
