package main

import (
	"context"
	"errors"
	"io"

	"encoding/json"
	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"strings"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

func methodsCalled(recorder *powerctltest.Recorder) []string {
	var methods []string
	for _, call := range recorder.Calls() {
		methods = append(methods, call.Controller+"/"+call.Channel+"/"+call.Method)
	}
	return methods
}

func countMethod(recorder *powerctltest.Recorder, method string) int {
	count := 0
	for _, call := range recorder.Calls() {
		if call.Method == method {
			count++
		}
	}
	return count
}

func requireContains(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
}

func TestTargetPower(t *testing.T) {
	t.Run("group off", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "lab-players", "off")
		requireEqual(t, code, 0)
		requireContains(t, stdout, "hd225  off  tswitch1:3\n", "xt5i   off  tswitch1:2\n", "ls445  off  tswitch16:11\n")
		requireEqual(t, countMethod(recorder, "SetPower"), 3)
	})

	t.Run("case insensitive", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		lower, _, _ := runForTest(t, env, "lab-players", "off")
		env, _ = fakeEnvironment(t, "", "")
		upper, _, code := runForTest(t, env, "LAB-PLAYERS", "OFF")
		requireEqual(t, code, 0)
		requireEqual(t, upper, lower)
	})

	t.Run("cycle with duration", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		clock := env.Clock.(*powerctltest.Clock)
		_, _, code := runForTest(t, env, "xt5", "cycle", "10s")
		requireEqual(t, code, 0)
		requireDeepEqual(t, clock.Sleeps(), []time.Duration{10 * time.Second})
		requireEqual(t, countMethod(recorder, "SetPower"), 2)
	})

	t.Run("quiet", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-q", "xt5i", "on")
		requireEqual(t, code, 0)
		requireEqual(t, stdout, "")
	})

	t.Run("json", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-o", "json", "xt5i", "on")
		requireEqual(t, code, 0)
		var decoded struct {
			Results []struct {
				Thing, Location, Operation, Status string
			}
			ExitCode int `json:"exit_code"`
		}
		if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
			t.Fatalf("%v: %s", err, stdout)
		}
		requireEqual(t, len(decoded.Results), 1)
		requireEqual(t, decoded.Results[0].Status, "ok")
		requireEqual(t, decoded.Results[0].Thing, "xt5i")
		requireEqual(t, decoded.ExitCode, 0)
	})

	t.Run("failing member", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		recorder.Fail("tswitch1", "3", errBoom)
		stdout, _, code := runForTest(t, env, "lab-players", "off")
		requireEqual(t, code, 2)
		requireContains(t, stdout, "failed", "boom")
	})

	t.Run("quiet failing member prints only the failure on stderr", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		recorder.Fail("tswitch1", "3", errBoom)
		stdout, stderr, code := runForTest(t, env, "-q", "lab-players", "off")
		requireEqual(t, code, 2)
		requireEqual(t, stdout, "")
		requireContains(t, stderr, "hd225", "failed", "boom")
		if strings.Contains(stderr, "xt5i") {
			t.Errorf("successful member printed under --quiet:\n%s", stderr)
		}
	})

	t.Run("quiet success prints nothing", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, stderr, code := runForTest(t, env, "-q", "lab-players", "off")
		requireEqual(t, code, 0)
		requireEqual(t, stdout, "")
		requireEqual(t, stderr, "")
	})

	t.Run("quiet refusal prints the refused thing on stderr", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, stderr, code := runForTest(t, env, "-q", "fuse", "off")
		requireEqual(t, code, 3)
		requireEqual(t, stdout, "")
		requireContains(t, stderr, "fuse", "refused")
	})

	t.Run("status without action", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		brightness := 50
		kelvin := 2700
		recorder.SetState("tswitch1", "2", powerctl.State{On: true, Brightness: &brightness, Kelvin: &kelvin})
		stdout, _, code := runForTest(t, env, "xt5i")
		requireEqual(t, code, 0)
		requireContains(t, stdout, "xt5i  on 50% 2700K  tswitch1:2\n")
		requireEqual(t, countMethod(recorder, "SetPower"), 0)
	})

	t.Run("status survives quiet", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-q", "desk-lamp")
		requireEqual(t, code, 0)
		requireContains(t, stdout, "desk-lamp")
	})

	t.Run("set level and color", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "desk-lamp", "30%", "warm")
		requireEqual(t, code, 0)
		requireContains(t, stdout, "desk-lamp", "30% 2700K")
		if countMethod(recorder, "SetBrightness") != 1 {
			t.Fatalf("calls: %v", methodsCalled(recorder))
		}
	})
}

func TestTargetResolutionErrors(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		wants []string
	}{
		{"unknown target", []string{"lab-plyers", "off"}, []string{`unknown target "lab-plyers"`, "did you mean: lab-players"}},
		{"unknown color", []string{"desk-lamp", "wram"}, []string{"wram", "did you mean: warm"}},
		{"unsupported color", []string{"shelf-light", "red"}, []string{"shelf-light", "color"}},
		{"bad action words", []string{"xt5i", "off", "now"}, []string{"off"}},
		{"unknown target no suggestion", []string{"zzzzzzzz"}, []string{`unknown target "zzzzzzzz"`}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			env, recorder := fakeEnvironment(t, "", "")
			stdout, stderr, code := runForTest(t, env, testCase.args...)
			requireEqual(t, code, ExitUsage)
			requireEqual(t, stdout, "")
			requireContains(t, stderr, testCase.wants...)
			requireEqual(t, len(recorder.Calls()), 0)
		})
	}
}

func TestTargetProtection(t *testing.T) {
	t.Run("confirm without terminal", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		_, stderr, code := runForTest(t, env, "dgx2", "off")
		requireEqual(t, code, ExitRefused)
		requireContains(t, stderr, "--force")
		requireEqual(t, countMethod(recorder, "SetPower"), 0)
	})

	t.Run("confirm accepted", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		env.IsTerminal = func() bool { return true }
		env.Stdin = strings.NewReader("y\n")
		_, stderr, code := runForTest(t, env, "dgx2", "off")
		requireEqual(t, code, 0)
		requireContains(t, stderr, "dgx2")
		requireEqual(t, countMethod(recorder, "SetPower"), 1)
	})

	t.Run("confirm declined", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		env.IsTerminal = func() bool { return true }
		env.Stdin = strings.NewReader("n\n")
		_, stderr, code := runForTest(t, env, "dgx2", "off")
		requireEqual(t, code, ExitRefused)
		requireEqual(t, countMethod(recorder, "SetPower"), 0)
		requireContains(t, stderr, "not confirmed: dgx2")
		if strings.Contains(stderr, "--force") {
			t.Errorf("stderr suggests --force after a declined prompt: %q", stderr)
		}
	})

	t.Run("declined mixed group still names --force for force-mode things", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "version: 1\ngroups:\n  danger: [dgx2, fuse]\n")
		env.IsTerminal = func() bool { return true }
		env.Stdin = strings.NewReader("n\n")
		_, stderr, code := runForTest(t, env, "danger", "off")
		requireEqual(t, code, ExitRefused)
		requireContains(t, stderr, "not confirmed: dgx2", "fuse (use --force")
		if strings.Contains(stderr, "dgx2 (use --force") || strings.Contains(stderr, "dgx2, fuse") {
			t.Errorf("stderr = %q, want dgx2 reported as not confirmed only", stderr)
		}
	})

	t.Run("force mode never prompts", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		env.IsTerminal = func() bool { return true }
		env.Stdin = strings.NewReader("y\n")
		_, stderr, code := runForTest(t, env, "fuse", "off")
		requireEqual(t, code, ExitRefused)
		if strings.Contains(stderr, "[y/N]") {
			t.Fatalf("prompted: %s", stderr)
		}
		requireContains(t, stderr, "--force")
		requireEqual(t, countMethod(recorder, "SetPower"), 0)
	})

	t.Run("force flag", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		_, _, code := runForTest(t, env, "-f", "fuse", "off")
		requireEqual(t, code, 0)
		requireEqual(t, countMethod(recorder, "SetPower"), 1)
	})

	t.Run("mixed group", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		stdout, stderr, code := runForTest(t, env, "ai-rack", "off")
		requireEqual(t, code, ExitRefused)
		requireContains(t, stdout, "rack-fan  off", "dgx2")
		requireContains(t, stderr, "--force", "dgx2")
		requireEqual(t, countMethod(recorder, "SetPower"), 1)
	})

	t.Run("on is never restricted", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		_, _, code := runForTest(t, env, "fuse", "on")
		requireEqual(t, code, 0)
	})
}

func TestTargetDryRun(t *testing.T) {
	t.Run("toggle", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-n", "lab-players", "toggle")
		requireEqual(t, code, 0)
		requireContains(t, stdout, "would toggle")
		requireEqual(t, len(recorder.Calls()), 0)
	})

	t.Run("relative level", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-n", "desk-lamp", "+10")
		requireEqual(t, code, 0)
		requireContains(t, stdout, "would set +10%")
		requireEqual(t, len(recorder.Calls()), 0)
	})

	t.Run("json", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-n", "-o", "json", "xt5i", "off")
		requireEqual(t, code, 0)
		requireContains(t, stdout, `"status": "planned"`)
	})
}

func TestConfirm(t *testing.T) {
	for input, want := range map[string]bool{"y\n": true, "YES\n": true, " Yes \n": true, "n\n": false, "\n": false, "": false, "yep\n": false, "y": true} {
		env, _ := fakeEnvironment(t, "", "")
		env.Stdin = strings.NewReader(input)
		env.Stderr = &strings.Builder{}
		got, err := confirm(context.Background(), env, "go? ")
		if err != nil || got != want {
			t.Errorf("confirm(%q) = %v, %v; want %v", input, got, err, want)
		}
	}
}

func TestConfirmCancelled(t *testing.T) {
	env, _ := fakeEnvironment(t, "", "")
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	env.Stdin = reader
	env.Stderr = &strings.Builder{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	type outcome struct {
		confirmed bool
		err       error
	}
	done := make(chan outcome, 1)
	go func() {
		confirmed, err := confirm(ctx, env, "go? ")
		done <- outcome{confirmed, err}
	}()
	select {
	case got := <-done:
		if got.confirmed || !errors.Is(got.err, context.Canceled) {
			t.Errorf("confirm = %v, %v; want false, context.Canceled", got.confirmed, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("confirm did not return after cancellation")
	}
}

func TestReleaseSignalsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	released := make(chan struct{})
	releaseSignalsOnCancel(ctx, func() { close(released) })
	cancel()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("stop was not called after the context ended")
	}
}

var errBoom = errors.New("boom")
