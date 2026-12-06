package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
	"github.com/emergingrobotics/powerctl/version"
)

const (
	sharedConfigFixture = "../../pkg/powerctl/testdata/fake.yaml"
	sharedGroupsFixture = "../../pkg/powerctl/testdata/fake-groups.yaml"
)

func readFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// fakeEnvironment writes the YAML to a temp dir; an empty string selects the
// shared fixture. PCTL_TEST_UNSET is set so credential checks pass by default.
func fakeEnvironment(t *testing.T, configYAML, groupsYAML string) (Environment, *powerctltest.Recorder) {
	t.Helper()
	if configYAML == "" {
		configYAML = readFixture(t, sharedConfigFixture)
	}
	if groupsYAML == "" {
		groupsYAML = readFixture(t, sharedGroupsFixture)
	}
	directory := t.TempDir()
	configPath := filepath.Join(directory, "config.yaml")
	groupsPath := filepath.Join(directory, "fake-groups.yaml")
	if err := os.WriteFile(configPath, []byte(configYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(groupsPath, []byte(groupsYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := powerctltest.NewRecorder()
	registry, err := powerctl.NewRegistry(powerctltest.NewDriver(recorder))
	if err != nil {
		t.Fatal(err)
	}
	variables := map[string]string{"PCTL_CONFIG": configPath, "PCTL_GROUPS": groupsPath}
	return Environment{
		Stdin:  strings.NewReader(""),
		Getenv: func(name string) string { return variables[name] },
		LookupEnv: func(name string) (string, bool) {
			if name == "PCTL_TEST_UNSET" {
				return "dummy", true
			}
			value, found := variables[name]
			return value, found
		},
		IsTerminal: func() bool { return false },
		HomeDir:    t.TempDir(),
		Registry:   registry,
		Clock:      &powerctltest.Clock{},
	}, recorder
}

func runForTest(t *testing.T, env Environment, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	env.Stdout = &out
	env.Stderr = &errOut
	code = run(context.Background(), args, env)
	return out.String(), errOut.String(), code
}

func TestRunFoundation(t *testing.T) {
	t.Run("--version prints the bare version", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "--version")
		requireEqual(t, stdout, version.Version+"\n")
		requireEqual(t, code, 0)
	})

	t.Run("version", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "version")
		requireEqual(t, stdout, "pctl "+version.Version+"\n")
		requireEqual(t, code, 0)
	})

	t.Run("help", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "help")
		requireEqual(t, code, 0)
		for _, want := range []string{"version", "config path", "--output", "--dry-run", "Exit codes"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("help lacks %q:\n%s", want, stdout)
			}
		}
	})

	for _, flag := range []string{"--help", "-h"} {
		t.Run(flag, func(t *testing.T) {
			env, _ := fakeEnvironment(t, "", "")
			stdout, stderr, code := runForTest(t, env, flag)
			requireEqual(t, code, 0)
			requireEqual(t, stderr, "")
			requireContains(t, stdout, "Usage:", "Exit codes")
			stdout, _, code = runForTest(t, env, "xt5i", flag)
			requireEqual(t, code, 0)
			requireContains(t, stdout, "Usage:")
		})
	}

	t.Run("help columns line up", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, _ := runForTest(t, env, "help")
		summaryColumns := map[int]bool{}
		for _, entry := range commandTable() {
			for _, line := range strings.Split(stdout, "\n") {
				if strings.HasPrefix(line, "  "+entry.name+" ") && strings.HasSuffix(line, entry.summary) {
					summaryColumns[len(line)-len(entry.summary)] = true
				}
			}
		}
		if len(summaryColumns) != 1 {
			t.Errorf("command summaries start at columns %v, want one column:\n%s", summaryColumns, stdout)
		}
	})

	for _, args := range [][]string{{"config"}, {"config", "bogus"}} {
		t.Run(strings.Join(args, " ")+" prints config usage", func(t *testing.T) {
			env, _ := fakeEnvironment(t, "", "")
			stdout, stderr, code := runForTest(t, env, args...)
			requireEqual(t, code, 1)
			requireEqual(t, stdout, "")
			requireContains(t, stderr, "config <subcommand>", "config init", "config validate", "config check", "config path")
			if strings.Contains(stderr, "unknown target") {
				t.Errorf("stderr = %q, want config usage rather than unknown target", stderr)
			}
		})
	}

	t.Run("unknown config subcommand is named", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		_, stderr, _ := runForTest(t, env, "config", "bogus")
		requireContains(t, stderr, `unknown config subcommand "bogus"`)
	})

	t.Run("config path", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "config", "path")
		requireEqual(t, code, 0)
		want := "config: " + env.Getenv("PCTL_CONFIG") + "\ngroups: " + env.Getenv("PCTL_GROUPS") + "\n"
		requireEqual(t, stdout, want)
	})

	t.Run("config path without groups file", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		minimal := "version: 1\ncontrollers:\n  c:\n    type: fake\n    address: 1.2.3.4\nthings:\n  a:\n    controller: c\n    channel: \"1\"\n"
		if err := os.WriteFile(configPath, []byte(minimal), 0o600); err != nil {
			t.Fatal(err)
		}
		env.Getenv = func(name string) string {
			if name == "PCTL_CONFIG" {
				return configPath
			}
			return ""
		}
		stdout, stderr, code := runForTest(t, env, "config", "path")
		requireEqual(t, code, 0)
		if !strings.Contains(stdout, "groups: (none)\n") {
			t.Fatalf("stdout = %q stderr = %q", stdout, stderr)
		}
	})

	t.Run("config path json", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-o", "json", "config", "path")
		requireEqual(t, code, 0)
		if !strings.Contains(stdout, `"config"`) || !strings.Contains(stdout, `"groups"`) {
			t.Fatalf("stdout = %q", stdout)
		}
	})

	t.Run("quiet does not suppress query output", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-q", "config", "path")
		requireEqual(t, code, 0)
		if !strings.Contains(stdout, "config: ") {
			t.Fatalf("stdout = %q", stdout)
		}
		stdout, _, code = runForTest(t, env, "-q", "version")
		requireEqual(t, code, 0)
		requireEqual(t, stdout, "pctl "+version.Version+"\n")
	})

	t.Run("config path with invalid config", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "version: 1\nbogus_key: true\ngroups_file: fake-groups.yaml\n", "")
		stdout, stderr, code := runForTest(t, env, "config", "path")
		requireEqual(t, code, 0)
		want := "config: " + env.Getenv("PCTL_CONFIG") + "\ngroups: " + filepath.Join(filepath.Dir(env.Getenv("PCTL_CONFIG")), "fake-groups.yaml") + "\n"
		if stdout != want {
			t.Fatalf("stdout = %q want %q stderr = %q", stdout, want, stderr)
		}
	})

	t.Run("no args", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, stderr, code := runForTest(t, env)
		requireEqual(t, code, ExitUsage)
		requireEqual(t, stdout, "")
		if !strings.Contains(stderr, "Usage") {
			t.Fatalf("stderr = %q", stderr)
		}
	})

	t.Run("missing config file", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		missing := filepath.Join(t.TempDir(), "nope.yaml")
		env.Getenv = func(name string) string {
			if name == "PCTL_CONFIG" {
				return missing
			}
			return ""
		}
		_, stderr, code := runForTest(t, env, "config", "path")
		requireEqual(t, code, ExitUsage)
		if !strings.HasPrefix(stderr, "pctl:") {
			t.Fatalf("stderr = %q", stderr)
		}
	})

	t.Run("bad output format", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		_, stderr, code := runForTest(t, env, "-o", "yaml", "status")
		requireEqual(t, code, ExitUsage)
		if !strings.HasPrefix(stderr, "pctl:") {
			t.Fatalf("stderr = %q", stderr)
		}
	})

	t.Run("unknown flag", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		_, stderr, code := runForTest(t, env, "--bogus")
		requireEqual(t, code, ExitUsage)
		if !strings.HasPrefix(stderr, "pctl:") {
			t.Fatalf("stderr = %q", stderr)
		}
	})
}

func TestLoadManager(t *testing.T) {
	env, _ := fakeEnvironment(t, "", "")
	application := &app{options: GlobalOptions{Output: "text"}, env: env}
	manager, err := application.loadManager()
	if err != nil {
		t.Fatal(err)
	}
	if len(manager.Things()) == 0 {
		t.Fatal("expected things from the fixture")
	}
}

func TestNewPrinterRejectsUnknownFormat(t *testing.T) {
	if _, err := newPrinter(&bytes.Buffer{}, &bytes.Buffer{}, "yaml", false); err == nil {
		t.Fatal("expected error")
	}
}
