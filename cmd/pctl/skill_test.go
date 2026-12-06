package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/skill"
)

// skillEnvironment returns an Environment whose config file is malformed, so
// any test passing through it proves the skill commands never load config. It
// points HOME (and the legacy XDG_DATA_HOME) into a temp dir and unsets
// SM_DEFAULT_STORE_DIR, so the default store is <home>/skills and the
// developer's real store is never touched.
func skillEnvironment(t *testing.T) (Environment, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("SM_DEFAULT_STORE_DIR", "")
	if err := os.Unsetenv("SM_DEFAULT_STORE_DIR"); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(broken, []byte("things: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	variables := map[string]string{"PCTL_CONFIG": broken}
	return Environment{
		Stdin:      strings.NewReader(""),
		Getenv:     func(name string) string { return variables[name] },
		LookupEnv:  func(name string) (string, bool) { value, found := variables[name]; return value, found },
		IsTerminal: func() bool { return false },
		HomeDir:    home,
	}, home
}

func requireNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s exists (stat err %v); it must not have been written", path, err)
	}
}

func TestPrintSkill(t *testing.T) {
	want, err := skill.MD()
	if err != nil {
		t.Fatal(err)
	}
	env, home := skillEnvironment(t)
	before, _ := os.ReadDir(home)

	stdout, stderr, code := runForTest(t, env, "print-skill")
	requireEqual(t, code, ExitOK)
	requireEqual(t, stderr, "")
	if stdout != string(want) {
		t.Error("print-skill stdout is not the embedded SKILL.md byte for byte")
	}
	after, _ := os.ReadDir(home)
	requireEqual(t, len(after), len(before))

	_, _, code = runForTest(t, env, "print-skill", "extra")
	requireEqual(t, code, ExitUsage)
}

func TestInstallSkill_lifecycle(t *testing.T) {
	env, home := skillEnvironment(t)
	installed := filepath.Join(home, "skills", skill.Name, "SKILL.md")

	stdout, stderr, code := runForTest(t, env, "install-skill")
	requireEqual(t, code, ExitOK)
	requireEqual(t, stderr, "")
	requireContains(t, stdout, "installed skill pctl")
	requireNotExist(t, filepath.Join(home, "data", "skills"))

	stdout, _, code = runForTest(t, env, "install-skill")
	requireEqual(t, code, ExitOK)
	requireContains(t, stdout, "nothing changed")

	if err := os.WriteFile(installed, []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, stderr, code = runForTest(t, env, "install-skill")
	requireEqual(t, code, ExitRefused)
	requireContains(t, stderr, "pctl", "--force")
	if data, _ := os.ReadFile(installed); string(data) != "edited\n" {
		t.Error("a refused install changed the edited copy")
	}

	for _, args := range [][]string{{"install-skill", "--force"}, {"install-skill", "-f"}, {"-f", "install-skill"}} {
		if err := os.WriteFile(installed, []byte("edited\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout, _, code = runForTest(t, env, args...)
		requireEqual(t, code, ExitOK)
		requireContains(t, stdout, "replaced skill pctl")
	}
}

func TestInstallSkill_dir(t *testing.T) {
	env, home := skillEnvironment(t)
	envStore := filepath.Join(home, "env-store")
	t.Setenv("SM_DEFAULT_STORE_DIR", envStore)
	t.Chdir(home)

	for dir, want := range map[string]string{
		filepath.Join(home, "absolute"): filepath.Join(home, "absolute"),
		"~/tilde":                       filepath.Join(home, "tilde"),
		"relative":                      filepath.Join(home, "relative"),
	} {
		_, stderr, code := runForTest(t, env, "install-skill", "--dir", dir)
		requireEqual(t, code, ExitOK)
		requireEqual(t, stderr, "")
		if _, err := os.Stat(filepath.Join(want, skill.Name, "SKILL.md")); err != nil {
			t.Errorf("--dir %s: skill not installed under %s: %v", dir, want, err)
		}
	}

	_, stderr, code := runForTest(t, env, "install-skill", "--dir", "")
	requireEqual(t, code, ExitUsage)
	requireContains(t, stderr, "--dir")

	requireNotExist(t, envStore)
	requireNotExist(t, filepath.Join(home, "skills"))
}

func TestInstallSkill_invalidStoreVariableIsFailure(t *testing.T) {
	env, home := skillEnvironment(t)
	for _, value := range []string{"", "relative/skills"} {
		t.Setenv("SM_DEFAULT_STORE_DIR", value)
		_, stderr, code := runForTest(t, env, "install-skill")
		requireEqual(t, code, ExitFailure)
		requireContains(t, stderr, "SM_DEFAULT_STORE_DIR")
		requireNotExist(t, filepath.Join(home, "skills"))
	}
}

func TestSkillCommands_usage(t *testing.T) {
	env, _ := skillEnvironment(t)
	for _, args := range [][]string{{"install-skill", "-h"}, {"install-skill", "--help"}, {"print-skill", "--help"}} {
		stdout, _, code := runForTest(t, env, args...)
		requireEqual(t, code, ExitOK)
		requireContains(t, stdout, "Usage: pctl "+args[0])
	}
	for _, args := range [][]string{{"install-skill", "--bogus"}, {"install-skill", "extra"}} {
		_, stderr, code := runForTest(t, env, args...)
		requireEqual(t, code, ExitUsage)
		requireContains(t, stderr, "Usage: pctl install-skill")
	}
	stdout, _, _ := runForTest(t, env, "help")
	requireContains(t, stdout, "install-skill", "print-skill")
}
