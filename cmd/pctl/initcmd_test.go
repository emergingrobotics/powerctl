package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/all"
)

func initEnvironment(t *testing.T) (Environment, string) {
	t.Helper()
	home := t.TempDir()
	return Environment{
		Getenv:   func(string) string { return "" },
		HomeDir:  home,
		Registry: all.Registry(),
	}, filepath.Join(home, ".config", "pctl")
}

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	requireEqual(t, info.Mode().Perm(), want)
}

func TestConfigInit(t *testing.T) {
	t.Run("writes both files that load and build", func(t *testing.T) {
		env, directory := initEnvironment(t)
		stdout, stderr, code := runForTest(t, env, "config", "init")
		requireEqual(t, code, 0)
		requireEqual(t, stderr, "")
		configPath := filepath.Join(directory, "config.yaml")
		groupsPath := filepath.Join(directory, "groups.yaml")
		for _, want := range []string{"wrote " + configPath + "\n", "wrote " + groupsPath + "\n", "pctl config validate"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout lacks %q:\n%s", want, stdout)
			}
		}
		requireMode(t, configPath, 0o600)
		requireMode(t, groupsPath, 0o600)
		requireMode(t, directory, 0o700)

		cfg, err := config.Load(config.Paths{Config: configPath, SystemGroups: filepath.Join(env.HomeDir, "none")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := powerctl.New(cfg, env.Registry); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Groups) == 0 {
			t.Error("groups template defined no groups")
		}
	})

	t.Run("templates hold no secrets", func(t *testing.T) {
		for _, template := range []string{configTemplate, groupsTemplate} {
			for _, line := range strings.Split(template, "\n") {
				code, _, _ := strings.Cut(line, "#")
				if strings.Contains(code, "password:") || strings.Contains(code, "username:") {
					t.Errorf("literal credential key: %q", line)
				}
			}
		}
	})

	t.Run("second run refuses and leaves files unchanged", func(t *testing.T) {
		env, directory := initEnvironment(t)
		_, _, code := runForTest(t, env, "config", "init")
		requireEqual(t, code, 0)
		configPath := filepath.Join(directory, "config.yaml")
		if err := os.WriteFile(configPath, []byte("sentinel"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, stderr, code := runForTest(t, env, "config", "init")
		requireEqual(t, code, 1)
		if !strings.Contains(stderr, "already exists") {
			t.Errorf("stderr = %q", stderr)
		}
		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		requireEqual(t, string(data), "sentinel")
	})

	t.Run("existing groups file blocks config creation", func(t *testing.T) {
		env, directory := initEnvironment(t)
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "groups.yaml"), []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, stderr, code := runForTest(t, env, "config", "init")
		requireEqual(t, code, 1)
		if !strings.Contains(stderr, "already exists") {
			t.Errorf("stderr = %q", stderr)
		}
		if _, err := os.Stat(filepath.Join(directory, "config.yaml")); !os.IsNotExist(err) {
			t.Errorf("config.yaml was created: %v", err)
		}
	})

	t.Run("flags choose the paths and non-sibling groups prints a note", func(t *testing.T) {
		env, _ := initEnvironment(t)
		target := t.TempDir()
		configPath := filepath.Join(target, "a", "main.yaml")
		groupsPath := filepath.Join(target, "b", "g.yaml")
		stdout, stderr, code := runForTest(t, env, "--config", configPath, "--groups", groupsPath, "config", "init")
		requireEqual(t, code, 0)
		for _, path := range []string{configPath, groupsPath} {
			requireMode(t, path, 0o600)
			if !strings.Contains(stdout, "wrote "+path+"\n") {
				t.Errorf("stdout lacks %s:\n%s", path, stdout)
			}
		}
		if !strings.Contains(stderr, "PCTL_GROUPS") {
			t.Errorf("stderr lacks note: %q", stderr)
		}
	})

	t.Run("environment variables choose the paths when flags are absent", func(t *testing.T) {
		env, defaultDirectory := initEnvironment(t)
		target := t.TempDir()
		configPath := filepath.Join(target, "a", "main.yaml")
		groupsPath := filepath.Join(target, "b", "g.yaml")
		variables := map[string]string{"PCTL_CONFIG": configPath, "PCTL_GROUPS": groupsPath}
		env.Getenv = func(name string) string { return variables[name] }
		stdout, stderr, code := runForTest(t, env, "config", "init")
		requireEqual(t, code, 0)
		requireEqual(t, stderr, "")
		for _, path := range []string{configPath, groupsPath} {
			requireMode(t, path, 0o600)
			requireContains(t, stdout, "wrote "+path+"\n")
		}
		if _, err := os.Stat(defaultDirectory); !os.IsNotExist(err) {
			t.Errorf("default directory was created: %v", err)
		}
	})

	t.Run("PCTL_CONFIG alone puts groups next to it", func(t *testing.T) {
		env, _ := initEnvironment(t)
		configPath := filepath.Join(t.TempDir(), "main.yaml")
		env.Getenv = func(name string) string {
			if name == "PCTL_CONFIG" {
				return configPath
			}
			return ""
		}
		_, _, code := runForTest(t, env, "config", "init")
		requireEqual(t, code, 0)
		requireMode(t, filepath.Join(filepath.Dir(configPath), "groups.yaml"), 0o600)
	})

	t.Run("flags win over environment variables", func(t *testing.T) {
		env, _ := initEnvironment(t)
		target := t.TempDir()
		flagConfig := filepath.Join(target, "flag", "config.yaml")
		variables := map[string]string{"PCTL_CONFIG": filepath.Join(target, "env", "config.yaml")}
		env.Getenv = func(name string) string { return variables[name] }
		_, _, code := runForTest(t, env, "--config", flagConfig, "config", "init")
		requireEqual(t, code, 0)
		requireMode(t, flagConfig, 0o600)
		if _, err := os.Stat(filepath.Join(target, "env")); !os.IsNotExist(err) {
			t.Errorf("environment path used despite the flag: %v", err)
		}
	})

	t.Run("failed second write removes the first file", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores directory permissions")
		}
		env, _ := initEnvironment(t)
		target := t.TempDir()
		configPath := filepath.Join(target, "main.yaml")
		// The pre-checks pass because the directory exists; creating the file in it then fails.
		readOnly := filepath.Join(target, "readonly")
		if err := os.Mkdir(readOnly, 0o500); err != nil {
			t.Fatal(err)
		}
		_, stderr, code := runForTest(t, env, "--config", configPath, "--groups", filepath.Join(readOnly, "g.yaml"), "config", "init")
		requireEqual(t, code, 1)
		if !strings.Contains(stderr, "permission denied") {
			t.Errorf("stderr = %q", stderr)
		}
		if _, err := os.Stat(configPath); !os.IsNotExist(err) {
			t.Errorf("config file not removed: %v", err)
		}
	})
}
