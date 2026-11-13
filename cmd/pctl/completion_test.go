package main

import (
	"strings"
	"testing"
)

func completeLines(t *testing.T, environment Environment, args ...string) []string {
	t.Helper()
	stdout, stderr, code := runForTest(t, environment, append([]string{"__complete"}, args...)...)
	requireEqual(t, code, 0)
	requireEqual(t, stderr, "")
	if stdout == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
}

func requireCandidates(t *testing.T, lines []string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		found := false
		for _, line := range lines {
			found = found || line == want
		}
		if !found {
			t.Errorf("candidates lack %q: %v", want, lines)
		}
	}
}

func requireNoCandidate(t *testing.T, lines []string, unwanted string) {
	t.Helper()
	for _, line := range lines {
		if line == unwanted {
			t.Errorf("candidates unexpectedly contain %q", unwanted)
		}
	}
}

func TestComplete(t *testing.T) {
	t.Run("first word offers commands, things, aliases and groups", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		lines := completeLines(t, environment, "")
		requireCandidates(t, lines, "status", "completion", "xt5i", "xt5", "bench", "lab-players")
		requireNoCandidate(t, lines, "__complete")
	})

	t.Run("first word filters by prefix, sorted and unique", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		lines := completeLines(t, environment, "bench")
		requireCandidates(t, lines, "bench", "bench-strip", "bench-xt")
		for index, line := range lines {
			if !strings.HasPrefix(line, "bench") {
				t.Errorf("unexpected candidate %q", line)
			}
			if index > 0 && lines[index-1] >= line {
				t.Errorf("not sorted and unique: %v", lines)
			}
		}
	})

	t.Run("group target offers builtins, group actions, levels and colors", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		lines := completeLines(t, environment, "bench", "")
		requireCandidates(t, lines, "startup", "off", "warm", "half", "toggle")
	})

	t.Run("thing target does not offer group actions", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		lines := completeLines(t, environment, "xt5i", "")
		requireCandidates(t, lines, "off")
		requireNoCandidate(t, lines, "startup")
	})

	t.Run("config subcommands", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		lines := completeLines(t, environment, "config", "")
		requireEqual(t, strings.Join(lines, ","), "check,init,path,validate")
	})

	t.Run("completion shells", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		lines := completeLines(t, environment, "completion", "")
		requireEqual(t, strings.Join(lines, ","), "bash,fish,zsh")
	})

	t.Run("global flags are honored", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		lines := completeLines(t, environment, "--config", "/nonexistent.yaml", "")
		requireEqual(t, len(lines), 0)
	})

	t.Run("missing config prints nothing and exits 0", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		environment.Getenv = func(string) string { return "" }
		environment.HomeDir = t.TempDir()
		lines := completeLines(t, environment, "")
		requireEqual(t, len(lines), 0)
	})

	t.Run("partial flag word prints nothing and exits 0", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		lines := completeLines(t, environment, "--bogus")
		requireEqual(t, len(lines), 0)
	})
}

func TestCompletionScripts(t *testing.T) {
	wantFragments := map[string][]string{
		"bash": {"__complete", "complete -F"},
		"zsh":  {"__complete", "compdef"},
		"fish": {"__complete", "complete -c pctl"},
	}
	for shell, fragments := range wantFragments {
		t.Run(shell, func(t *testing.T) {
			environment, _ := fakeEnvironment(t, "", "")
			stdout, _, code := runForTest(t, environment, "-q", "completion", shell)
			requireEqual(t, code, 0)
			for _, fragment := range fragments {
				if !strings.Contains(stdout, fragment) {
					t.Errorf("%s script lacks %q:\n%s", shell, fragment, stdout)
				}
			}
		})
	}

	// macOS ships bash 3.2, which has no mapfile.
	t.Run("bash script avoids bash 4 builtins", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, environment, "completion", "bash")
		requireEqual(t, code, 0)
		for _, builtin := range []string{"mapfile", "readarray"} {
			if strings.Contains(stdout, builtin) {
				t.Errorf("bash script uses %s:\n%s", builtin, stdout)
			}
		}
		requireContains(t, stdout, "while IFS= read -r", `COMPREPLY+=("$`)
	})

	t.Run("unknown shell", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		_, _, code := runForTest(t, environment, "completion", "tcsh")
		requireEqual(t, code, 1)
	})

	t.Run("missing shell", func(t *testing.T) {
		environment, _ := fakeEnvironment(t, "", "")
		_, _, code := runForTest(t, environment, "completion")
		requireEqual(t, code, 1)
	})
}
