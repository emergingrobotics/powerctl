package powerctl_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

func newSequenceManager(t *testing.T) (*powerctl.Manager, *powerctltest.Recorder, *powerctltest.Clock) {
	t.Helper()
	clock := &powerctltest.Clock{}
	manager, recorder := newFakeManager(t, powerctl.WithClock(clock))
	return manager, recorder, clock
}

func callControllers(recorder *powerctltest.Recorder) []string {
	var controllers []string
	for _, call := range recorder.Calls() {
		controllers = append(controllers, call.Controller)
	}
	return controllers
}

func TestSequenceOrderAndDelay(t *testing.T) {
	manager, recorder, clock := newSequenceManager(t)
	report, err := manager.RunGroupAction(context.Background(), "bench", "startup", powerctl.Authorization{})
	if err != nil {
		t.Fatalf("RunGroupAction: %v", err)
	}
	if code := report.ExitCode(); code != powerctl.ExitOK {
		t.Errorf("ExitCode = %d, want 0", code)
	}
	if sleeps := clock.Sleeps(); !slices.Equal(sleeps, []time.Duration{2 * time.Second}) {
		t.Errorf("sleeps = %v, want [2s]", sleeps)
	}
	if len(report.Steps) != 3 {
		t.Fatalf("steps = %d, want 3", len(report.Steps))
	}
	for position, step := range report.Steps {
		if step.Index != position+1 || step.Status != powerctl.StatusOK {
			t.Errorf("step %d = index %d status %s", position+1, step.Index, step.Status)
		}
	}
	if report.Steps[1].Delay != 2*time.Second {
		t.Errorf("step 2 delay = %v", report.Steps[1].Delay)
	}

	controllers := callControllers(recorder)
	first, last := controllers[0], controllers[len(controllers)-1]
	if first != "sonoff-bench" {
		t.Errorf("first call on %q, want bench-strip controller sonoff-bench", first)
	}
	if last == "tswitch1" || last == "sonoff-bench" {
		t.Errorf("last call on %q, want the desk-lamp controller", last)
	}
	calls := recorder.Calls()
	if calls[len(calls)-1].Method != "SetBrightness" && calls[len(calls)-1].Method != "SetColorTemperature" {
		t.Errorf("last call %+v, want a desk-lamp setting", calls[len(calls)-1])
	}
	for _, call := range calls[1 : len(calls)-2] {
		if call.Method != "SetPower" || call.Controller == "sonoff-bench" {
			t.Errorf("middle call %+v, want a lab-players power call", call)
		}
	}
}

func TestSequenceFailureHandling(t *testing.T) {
	t.Run("continues by default", func(t *testing.T) {
		manager, recorder, _ := newSequenceManager(t)
		recorder.Fail("tswitch1", "2", errors.New("port stuck"))
		report, err := manager.RunGroupAction(context.Background(), "bench", "startup", powerctl.Authorization{})
		if err != nil {
			t.Fatalf("RunGroupAction: %v", err)
		}
		want := []powerctl.ResultStatus{powerctl.StatusOK, powerctl.StatusFailed, powerctl.StatusOK}
		for position, step := range report.Steps {
			if step.Status != want[position] {
				t.Errorf("step %d status = %s, want %s", position+1, step.Status, want[position])
			}
		}
		if code := report.ExitCode(); code != powerctl.ExitFailure {
			t.Errorf("ExitCode = %d, want 2", code)
		}
	})
	t.Run("stop_on_error skips the rest", func(t *testing.T) {
		manager, recorder, clock := newSequenceManager(t)
		recorder.Fail("sonoff-bench", "1", errors.New("relay stuck"))
		report, err := manager.RunGroupAction(context.Background(), "bench", "startup", powerctl.Authorization{})
		if err != nil {
			t.Fatalf("RunGroupAction: %v", err)
		}
		want := []powerctl.ResultStatus{powerctl.StatusFailed, powerctl.StatusSkipped, powerctl.StatusSkipped}
		for position, step := range report.Steps {
			if step.Status != want[position] {
				t.Errorf("step %d status = %s, want %s", position+1, step.Status, want[position])
			}
		}
		for _, call := range recorder.Calls() {
			if call.Controller == "tswitch1" {
				t.Errorf("lab-players called after stop_on_error: %+v", call)
			}
		}
		if len(clock.Sleeps()) != 0 {
			t.Errorf("skipped step slept: %v", clock.Sleeps())
		}
		if code := report.ExitCode(); code != powerctl.ExitFailure {
			t.Errorf("ExitCode = %d, want 2", code)
		}
	})
}

func TestSequenceProtection(t *testing.T) {
	manager, recorder, _ := newSequenceManager(t)
	dgx2, err := manager.Thing("dgx2")
	if err != nil {
		t.Fatal(err)
	}

	plan, err := manager.PlanGroupAction("ai-rack", "down")
	if err != nil {
		t.Fatalf("PlanGroupAction: %v", err)
	}
	if len(plan.Protected) != 1 || plan.Protected[0].Index != 1 || plan.Protected[0].Thing.Name != dgx2.Name || plan.Protected[0].Operation != "off" {
		t.Fatalf("Protected = %+v, want [{1 dgx2 off}]", plan.Protected)
	}
	if plan.Authorized(powerctl.Authorization{}) {
		t.Error("Authorized(empty) = true")
	}

	_, err = manager.RunSequence(context.Background(), plan, powerctl.Authorization{})
	var refused *powerctl.RefusedError
	if !errors.As(err, &refused) || len(refused.Steps) != 1 {
		t.Fatalf("err = %v, want *RefusedError with one step", err)
	}
	if calls := recorder.Calls(); len(calls) != 0 {
		t.Fatalf("refused sequence made calls: %+v", calls)
	}

	report, err := manager.RunSequence(context.Background(), plan, powerctl.Authorization{Confirmed: true})
	if err != nil {
		t.Fatalf("confirmed run: %v", err)
	}
	if code := report.ExitCode(); code != powerctl.ExitOK {
		t.Errorf("ExitCode = %d, want 0", code)
	}

	up, err := manager.PlanGroupAction("ai-rack", "up")
	if err != nil {
		t.Fatal(err)
	}
	if len(up.Protected) != 0 {
		t.Errorf("up Protected = %+v, want none", up.Protected)
	}
}

func TestSequenceProtectsToggleAndCycle(t *testing.T) {
	manager, _, _ := newSequenceManager(t)
	manager.Config().Groups["ai-rack"].Actions["flip"] = configAction("flip", "dgx2", "toggle")
	manager.Config().Groups["ai-rack"].Actions["reboot"] = configAction("reboot", "dgx2", "cycle 10s")
	for action, operation := range map[string]string{"flip": "toggle", "reboot": "cycle 10s"} {
		plan, err := manager.PlanGroupAction("ai-rack", action)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Protected) != 1 || plan.Protected[0].Operation != operation {
			t.Errorf("%s Protected = %+v", action, plan.Protected)
		}
	}
}

// cancellingClock cancels the run when asked to sleep for the given duration,
// as a user interrupt during that delay would.
type cancellingClock struct {
	cancel context.CancelFunc
	on     time.Duration
}

func (c cancellingClock) Sleep(ctx context.Context, d time.Duration) error {
	if d == c.on {
		c.cancel()
	}
	return ctx.Err()
}

func TestSequenceCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager, recorder := newFakeManager(t, powerctl.WithClock(cancellingClock{cancel: cancel, on: 2 * time.Second}))
	report, err := manager.RunGroupAction(ctx, "bench", "startup", powerctl.Authorization{})
	if err != nil {
		t.Fatalf("RunGroupAction: %v", err)
	}
	want := []powerctl.ResultStatus{powerctl.StatusOK, powerctl.StatusSkipped, powerctl.StatusSkipped}
	for position, step := range report.Steps {
		if step.Status != want[position] {
			t.Errorf("step %d status = %s, want %s", position+1, step.Status, want[position])
		}
	}
	if code := report.ExitCode(); code != powerctl.ExitFailure {
		t.Errorf("ExitCode = %d, want 2", code)
	}
	if len(recorder.Calls()) != 1 {
		t.Errorf("calls = %+v, want only step 1", recorder.Calls())
	}
}

func TestSequenceUnknownAction(t *testing.T) {
	manager, _, _ := newSequenceManager(t)
	_, err := manager.PlanGroupAction("bench", "nope")
	var unknown *powerctl.UnknownGroupActionError
	if !errors.As(err, &unknown) || unknown.Group != "bench" || unknown.Action != "nope" {
		t.Fatalf("err = %v, want UnknownGroupActionError", err)
	}
	var unknownTarget *powerctl.UnknownTargetError
	if _, err := manager.PlanGroupAction("nogroup", "startup"); !errors.As(err, &unknownTarget) || unknownTarget.Name != "nogroup" {
		t.Fatalf("unknown group err = %v, want UnknownTargetError naming nogroup", err)
	}
	if _, err := manager.PlanGroupAction("xt5i", "startup"); !errors.As(err, &unknownTarget) {
		t.Fatalf("thing as group err = %v, want UnknownTargetError", err)
	}
}

func TestSequenceNamesAreCaseInsensitive(t *testing.T) {
	manager, _, _ := newSequenceManager(t)
	plan, err := manager.PlanGroupAction("Bench", "StartUp")
	if err != nil {
		t.Fatalf("PlanGroupAction: %v", err)
	}
	if plan.Group != "bench" || plan.Action != "startup" {
		t.Errorf("plan names = %q %q, want bench startup", plan.Group, plan.Action)
	}
	if _, err := manager.RunGroupAction(context.Background(), "BENCH", "Startup", powerctl.Authorization{}); err != nil {
		t.Errorf("RunGroupAction: %v", err)
	}
}

func configAction(name, target, action string) config.GroupAction {
	return config.GroupAction{Name: name, Steps: []config.Step{{Target: target, Action: action}}}
}
