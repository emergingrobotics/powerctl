package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testLocator(variables map[string]string, existing ...string) Locator {
	present := map[string]bool{}
	for _, path := range existing {
		present[path] = true
	}
	return Locator{
		Getenv:     func(key string) string { return variables[key] },
		HomeDir:    "/home/u",
		SystemDir:  "/etc/pctl",
		FileExists: func(path string) bool { return present[path] },
	}
}

func TestLocatorResolve(t *testing.T) {
	const (
		xdgConfig  = "/xdg/pctl/config.yaml"
		homeConfig = "/home/u/.config/pctl/config.yaml"
		sysConfig  = "/etc/pctl/config.yaml"
	)
	cases := []struct {
		name       string
		variables  map[string]string
		existing   []string
		flag       string
		groupsFlag string
		want       string
		wantGroups string
	}{
		{"flag beats env", map[string]string{"PCTL_CONFIG": "/env.yaml"}, []string{xdgConfig}, "/flag.yaml", "", "/flag.yaml", ""},
		{"env beats xdg", map[string]string{"PCTL_CONFIG": "/env.yaml", "XDG_CONFIG_HOME": "/xdg"}, []string{xdgConfig}, "", "", "/env.yaml", ""},
		{"xdg", map[string]string{"XDG_CONFIG_HOME": "/xdg"}, []string{xdgConfig, sysConfig}, "", "", xdgConfig, ""},
		{"home fallback", nil, []string{homeConfig, sysConfig}, "", "", homeConfig, ""},
		{"system", nil, []string{sysConfig}, "", "", sysConfig, ""},
		{"groups flag", map[string]string{"PCTL_GROUPS": "/env-g.yaml"}, []string{sysConfig}, "", "/flag-g.yaml", sysConfig, "/flag-g.yaml"},
		{"groups env", map[string]string{"PCTL_GROUPS": "/env-g.yaml"}, []string{sysConfig}, "", "", sysConfig, "/env-g.yaml"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			paths, err := testLocator(testCase.variables, testCase.existing...).Resolve(testCase.flag, testCase.groupsFlag)
			if err != nil {
				t.Fatal(err)
			}
			if paths.Config != testCase.want || paths.Groups != testCase.wantGroups || paths.SystemGroups != "/etc/pctl/groups.yaml" {
				t.Fatalf("paths = %+v", paths)
			}
		})
	}
}

func TestLocatorResolveNoConfig(t *testing.T) {
	_, err := testLocator(nil).Resolve("", "")
	if !errors.Is(err, ErrNoConfig) || !strings.Contains(err.Error(), "pctl config init") {
		t.Fatalf("err = %v", err)
	}
}

func TestLocatorDefaultConfigPath(t *testing.T) {
	if got := testLocator(nil).DefaultConfigPath(); got != "/home/u/.config/pctl/config.yaml" {
		t.Fatalf("got %q", got)
	}
	if got := testLocator(map[string]string{"XDG_CONFIG_HOME": "/xdg"}).DefaultConfigPath(); got != "/xdg/pctl/config.yaml" {
		t.Fatalf("got %q", got)
	}
}

const minimalThings = "things:\n  b:\n    type: tasmota\n    address: 10.0.0.1\n"
const minimalConfig = "version: 1\n" + minimalThings
const minimalGroups = "version: 1\ngroups:\n  a: [b]\n"

func writeFile(t *testing.T, directory, name, content string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadGroupsResolution(t *testing.T) {
	t.Run("sibling groups.yaml", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeFile(t, dir, "config.yaml", minimalConfig)
		sibling := writeFile(t, dir, "groups.yaml", minimalGroups)
		cfg, err := Load(Paths{Config: configPath, SystemGroups: filepath.Join(dir, "none.yaml")})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Paths.Groups != sibling || cfg.Paths.Config != configPath || len(cfg.Groups) != 1 {
			t.Fatalf("paths = %+v groups = %v", cfg.Paths, cfg.Groups)
		}
	})
	t.Run("groups_file relative to config dir", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeFile(t, dir, "config.yaml", "version: 1\ngroups_file: other.yaml\n"+minimalThings)
		writeFile(t, dir, "groups.yaml", "version: 1\ngroups:\n  sibling: [b]\n")
		other := writeFile(t, dir, "other.yaml", minimalGroups)
		cfg, err := Load(Paths{Config: configPath})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Paths.Groups != other || cfg.Groups["a"].Name != "a" {
			t.Fatalf("paths = %+v groups = %v", cfg.Paths, cfg.Groups)
		}
	})
	t.Run("groups_file missing is an error", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeFile(t, dir, "config.yaml", "version: 1\ngroups_file: absent.yaml\n"+minimalThings)
		writeFile(t, dir, "groups.yaml", minimalGroups)
		if _, err := Load(Paths{Config: configPath}); err == nil || !strings.Contains(err.Error(), "absent.yaml") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("explicit groups missing is an error", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeFile(t, dir, "config.yaml", minimalConfig)
		if _, err := Load(Paths{Config: configPath, Groups: filepath.Join(dir, "absent.yaml")}); err == nil {
			t.Fatal("want error")
		}
	})
	t.Run("explicit groups beats groups_file", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeFile(t, dir, "config.yaml", "version: 1\ngroups_file: absent.yaml\n"+minimalThings)
		explicit := writeFile(t, dir, "explicit.yaml", minimalGroups)
		cfg, err := Load(Paths{Config: configPath, Groups: explicit})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Paths.Groups != explicit {
			t.Fatalf("paths = %+v", cfg.Paths)
		}
	})
	t.Run("system groups fallback", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeFile(t, dir, "config.yaml", minimalConfig)
		system := writeFile(t, dir, "system-groups.yaml", minimalGroups)
		cfg, err := Load(Paths{Config: configPath, SystemGroups: system})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Paths.Groups != system {
			t.Fatalf("paths = %+v", cfg.Paths)
		}
	})
	t.Run("no groups anywhere", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeFile(t, dir, "config.yaml", minimalConfig)
		cfg, err := Load(Paths{Config: configPath, SystemGroups: filepath.Join(dir, "none.yaml")})
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Groups) != 0 || cfg.Paths.Groups != "" {
			t.Fatalf("groups = %v paths = %+v", cfg.Groups, cfg.Paths)
		}
	})
	t.Run("missing config", func(t *testing.T) {
		if _, err := Load(Paths{Config: filepath.Join(t.TempDir(), "nope.yaml")}); err == nil {
			t.Fatal("want error")
		}
	})
}
