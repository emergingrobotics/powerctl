package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

func TestGroupActionCLI(t *testing.T) {
	t.Run("startup layout", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		clock := env.Clock.(*powerctltest.Clock)
		stdout, _, code := runForTest(t, env, "bench", "startup")
		requireEqual(t, code, 0)
		lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
		requireEqual(t, len(lines), 5)
		requireDeepEqual(t, strings.Fields(lines[0]), []string{"step", "1", "bench-strip", "on", "ok"})
		requireContains(t, lines[1], "step 2  hd225", "on", "ok", "(after 2s)")
		for _, line := range lines[2:4] {
			if !strings.HasPrefix(line, "        ") || strings.Contains(line, "(after") {
				t.Errorf("continuation line wrong: %q", line)
			}
		}
		requireContains(t, lines[4], "step 3  desk-lamp", "ok")
		requireDeepEqual(t, clock.Sleeps(), []time.Duration{2 * time.Second})
		requireEqual(t, countMethod(recorder, "SetPower"), 4)
	})

	t.Run("protected sequence without terminal is refused", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		_, stderr, code := runForTest(t, env, "ai-rack", "down")
		requireEqual(t, code, ExitRefused)
		requireContains(t, stderr, "step 1", "dgx2", "--force")
		requireEqual(t, len(recorder.Calls()), 0)
	})

	t.Run("confirm accepted prompts once", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		env.IsTerminal = func() bool { return true }
		env.Stdin = strings.NewReader("y\n")
		_, stderr, code := runForTest(t, env, "ai-rack", "down")
		requireEqual(t, code, 0)
		requireEqual(t, strings.Count(stderr, "[y/N]"), 1)
		requireContains(t, stderr, "step 1  dgx2  off")
		requireEqual(t, countMethod(recorder, "SetPower"), 2)
	})

	t.Run("confirm declined runs nothing", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		env.IsTerminal = func() bool { return true }
		env.Stdin = strings.NewReader("n\n")
		_, stderr, code := runForTest(t, env, "ai-rack", "down")
		requireEqual(t, code, ExitRefused)
		requireEqual(t, len(recorder.Calls()), 0)
		requireContains(t, stderr, "not confirmed", "step 1")
		if strings.Contains(stderr, "--force") {
			t.Errorf("stderr suggests --force after a declined prompt: %q", stderr)
		}
	})

	t.Run("force flag", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		_, _, code := runForTest(t, env, "-f", "ai-rack", "down")
		requireEqual(t, code, 0)
		requireEqual(t, countMethod(recorder, "SetPower"), 2)
	})

	t.Run("dry run", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-n", "bench", "startup")
		requireEqual(t, code, 0)
		requireContains(t, stdout, "step 1", "would", "bench-strip", "step 2", "(after 2s)", "step 3", "desk-lamp")
		requireEqual(t, len(recorder.Calls()), 0)
	})

	t.Run("dry run survives quiet", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, _ := runForTest(t, env, "-q", "-n", "bench", "startup")
		requireContains(t, stdout, "would")
	})

	t.Run("quiet suppresses report", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-q", "bench", "startup")
		requireEqual(t, code, 0)
		requireEqual(t, stdout, "")
	})

	t.Run("quiet failing step prints only the failure on stderr", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		recorder.Fail("tswitch1", "2", errBoom)
		stdout, stderr, code := runForTest(t, env, "-q", "bench", "startup")
		requireEqual(t, code, 2)
		requireEqual(t, stdout, "")
		requireContains(t, stderr, "step 2", "xt5i", "failed", "boom")
		if strings.Contains(stderr, "hd225") || strings.Contains(stderr, "step 3") {
			t.Errorf("successful results printed under --quiet:\n%s", stderr)
		}
	})

	t.Run("failing step does not stop later steps", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		recorder.Fail("tswitch1", "2", errBoom)
		stdout, _, code := runForTest(t, env, "bench", "startup")
		requireEqual(t, code, 2)
		requireContains(t, stdout, "failed", "boom", "step 3")
		if !strings.Contains(strings.Split(stdout, "\n")[len(strings.Split(strings.TrimSpace(stdout), "\n"))-1], "ok") {
			t.Errorf("step 3 did not succeed:\n%s", stdout)
		}
	})

	t.Run("json", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-o", "json", "bench", "startup")
		requireEqual(t, code, 0)
		var decoded struct {
			Group, Action string
			Steps         []struct {
				Step    int
				Target  string
				Action  string
				Delay   string
				Status  string
				Results []struct{ Thing, Status string }
			}
			ExitCode int `json:"exit_code"`
		}
		if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
			t.Fatal(err)
		}
		requireEqual(t, decoded.Group, "bench")
		requireEqual(t, decoded.Action, "startup")
		requireEqual(t, len(decoded.Steps), 3)
		requireEqual(t, decoded.Steps[1].Delay, "2s")
		requireEqual(t, decoded.Steps[1].Step, 2)
		requireEqual(t, decoded.Steps[1].Target, "lab-players")
		requireEqual(t, len(decoded.Steps[1].Results), 3)
		requireEqual(t, decoded.Steps[0].Status, "ok")
	})

	t.Run("case insensitive action", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		_, _, code := runForTest(t, env, "BENCH", "StartUp")
		requireEqual(t, code, 0)
	})

	t.Run("typo suggests action", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		_, stderr, code := runForTest(t, env, "bench", "statup")
		requireEqual(t, code, 1)
		requireContains(t, stderr, "startup")
		requireEqual(t, len(recorder.Calls()), 0)
	})

	t.Run("builtin action on group still works", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		_, _, code := runForTest(t, env, "lab-players", "off")
		requireEqual(t, code, 0)
	})
}
