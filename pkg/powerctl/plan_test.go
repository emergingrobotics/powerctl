package powerctl_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

func planOf(t *testing.T, manager *powerctl.Manager, target string, action powerctl.Action, readState bool) *powerctl.Plan {
	t.Helper()
	plan, err := manager.Plan(context.Background(), target, action, powerctl.PlanOptions{ReadState: readState})
	if err != nil {
		t.Fatalf("Plan(%s, %s): %v", target, action, err)
	}
	return plan
}

func assertKinds(t *testing.T, plan *powerctl.Plan, wantNames []string, wantKind powerctl.OpKind) {
	t.Helper()
	var names []string
	for _, operation := range plan.Operations {
		names = append(names, operation.Thing.Name)
		if operation.Kind != wantKind {
			t.Errorf("%s: kind %v, want %v", operation.Thing.Name, operation.Kind, wantKind)
		}
	}
	if !slices.Equal(names, wantNames) {
		t.Errorf("things %v, want %v", names, wantNames)
	}
}

func stateCalls(recorder *powerctltest.Recorder) int {
	count := 0
	for _, call := range recorder.Calls() {
		if call.Method == "State" {
			count++
		}
	}
	return count
}

func TestPlanPower(t *testing.T) {
	manager, _ := newFakeManager(t)
	plan := planOf(t, manager, "lab-players", powerctl.Off(), false)
	assertKinds(t, plan, []string{"hd225", "ls445", "xt5i"}, powerctl.OpOff)
	if len(plan.NeedsAuthorization()) != 0 {
		t.Errorf("unprotected things need authorization")
	}
	if !planOf(t, manager, "dgx2", powerctl.Off(), false).Operations[0].NeedsAuthorization {
		t.Errorf("off of protected dgx2 should need authorization")
	}
	if planOf(t, manager, "dgx2", powerctl.On(), false).Operations[0].NeedsAuthorization {
		t.Errorf("on never needs authorization")
	}
	cycle := planOf(t, manager, "dgx2", powerctl.Cycle(0), false).Operations[0]
	if !cycle.NeedsAuthorization || cycle.Kind != powerctl.OpCycle || cycle.OffFor != 0 {
		t.Errorf("cycle op = %+v", cycle)
	}
	if got := planOf(t, manager, "xt5", powerctl.Cycle(10*time.Second), false).Operations[0].String(); got != "cycle 10s" {
		t.Errorf("String = %q", got)
	}

	_, err := manager.Plan(context.Background(), "nope", powerctl.On(), powerctl.PlanOptions{})
	var unknown *powerctl.UnknownTargetError
	if !errors.As(err, &unknown) || unknown.Name != "nope" {
		t.Errorf("err = %v, want UnknownTargetError nope", err)
	}
}

func TestPlanToggle(t *testing.T) {
	players := []string{"hd225", "ls445", "xt5i"}
	setOn := func(recorder *powerctltest.Recorder, controller, channel string, on bool) {
		recorder.SetState(controller, channel, powerctl.State{On: on})
	}

	t.Run("any on turns all off", func(t *testing.T) {
		manager, recorder := newFakeManager(t)
		setOn(recorder, "tswitch1", "2", true)
		assertKinds(t, planOf(t, manager, "lab-players", powerctl.Toggle(), true), players, powerctl.OpOff)
	})
	t.Run("all off turns all on", func(t *testing.T) {
		manager, _ := newFakeManager(t)
		assertKinds(t, planOf(t, manager, "lab-players", powerctl.Toggle(), true), players, powerctl.OpOn)
	})
	t.Run("unknown with none on fails every op", func(t *testing.T) {
		manager, recorder := newFakeManager(t)
		recorder.Fail("tswitch1", "3", errors.New("unreachable"))
		plan := planOf(t, manager, "lab-players", powerctl.Toggle(), true)
		for _, operation := range plan.Operations {
			if operation.Err == nil || !contains(operation.Err.Error(), "hd225") {
				t.Errorf("%s: err = %v, want mention of hd225", operation.Thing.Name, operation.Err)
			}
		}
	})
	t.Run("any on wins over unknown", func(t *testing.T) {
		manager, recorder := newFakeManager(t)
		setOn(recorder, "tswitch1", "2", true)
		recorder.Fail("tswitch1", "3", errors.New("unreachable"))
		assertKinds(t, planOf(t, manager, "lab-players", powerctl.Toggle(), true), players, powerctl.OpOff)
	})
	t.Run("without ReadState stays unresolved", func(t *testing.T) {
		manager, recorder := newFakeManager(t)
		assertKinds(t, planOf(t, manager, "lab-players", powerctl.Toggle(), false), players, powerctl.OpToggle)
		if stateCalls(recorder) != 0 {
			t.Errorf("state was read")
		}
		if !planOf(t, manager, "dgx2", powerctl.Toggle(), false).Operations[0].NeedsAuthorization {
			t.Errorf("unresolved toggle of protected thing needs authorization")
		}
	})
	t.Run("state reads serialize per controller", func(t *testing.T) {
		manager, recorder := newFakeManager(t)
		recorder.SetDelay(callDelay)
		assertKinds(t, planOf(t, manager, "lab-players", powerctl.Toggle(), true), players, powerctl.OpOn)
		if got := recorder.MaxConcurrent("tswitch1"); got != 1 {
			t.Errorf("MaxConcurrent(tswitch1) = %d, want 1", got)
		}
		if got := recorder.MaxConcurrentOverall(); got < 2 {
			t.Errorf("MaxConcurrentOverall = %d, want at least 2 (different controllers in parallel)", got)
		}
	})
	t.Run("protected thing", func(t *testing.T) {
		manager, recorder := newFakeManager(t)
		off := planOf(t, manager, "dgx2", powerctl.Toggle(), true).Operations[0]
		if off.Kind != powerctl.OpOn || off.NeedsAuthorization {
			t.Errorf("dgx2 off toggle = %+v", off)
		}
		setOn(recorder, "shelly-dgx2", "0", true)
		on := planOf(t, manager, "dgx2", powerctl.Toggle(), true).Operations[0]
		if on.Kind != powerctl.OpOff || !on.NeedsAuthorization {
			t.Errorf("dgx2 on toggle = %+v", on)
		}
	})
}

func contains(text, part string) bool { return strings.Contains(text, part) }

func TestPlanSet(t *testing.T) {
	manager, recorder := newFakeManager(t)

	setting := planOf(t, manager, "desk-lamp", powerctl.Set(powerctl.WithLevel("30%"), powerctl.WithColor("warm")), false).Operations[0]
	if setting.Kind != powerctl.OpSet || setting.Setting.Level.Percent != 30 || *setting.Setting.Color.Kelvin != 2700 {
		t.Errorf("set op = %+v", setting)
	}
	if setting.String() != "30% 2700K" {
		t.Errorf("String = %q", setting.String())
	}

	defaultOn := planOf(t, manager, "desk-lamp", powerctl.On(), false).Operations[0]
	if defaultOn.Kind != powerctl.OpSet || defaultOn.Setting.Level.Percent != 50 || *defaultOn.Setting.Color.Kelvin != 2700 || defaultOn.String() != "on 50% 2700K" {
		t.Errorf("default_on op = %+v (%s)", defaultOn, defaultOn)
	}

	for _, scenario := range []struct {
		brightness int
		delta      string
		want       int
	}{{95, "+10", 100}, {5, "-10", 1}, {40, "+10", 50}} {
		brightness := scenario.brightness
		recorder.SetState("desk-lamp", "0", powerctl.State{On: true, Brightness: &brightness})
		operation := planOf(t, manager, "desk-lamp", powerctl.Set(powerctl.WithLevel(scenario.delta)), true).Operations[0]
		if operation.Err != nil || operation.Setting.Level.Relative || operation.Setting.Level.Percent != scenario.want {
			t.Errorf("%d %s: op = %+v, want level %d", scenario.brightness, scenario.delta, operation, scenario.want)
		}
	}

	recorder.SetState("desk-lamp", "0", powerctl.State{On: true})
	if operation := planOf(t, manager, "desk-lamp", powerctl.Set(powerctl.WithLevel("+10")), true).Operations[0]; operation.Err == nil {
		t.Errorf("relative level with unknown brightness should set Err")
	}

	unresolved := planOf(t, manager, "desk-lamp", powerctl.Set(powerctl.WithLevel("+10")), false).Operations[0]
	if unresolved.Err != nil || !unresolved.Setting.Level.Relative || unresolved.String() != "+10%" {
		t.Errorf("unresolved relative op = %+v (%s)", unresolved, unresolved)
	}

	var unsupported *powerctl.UnsupportedError
	_, err := manager.Plan(context.Background(), "shelf-light", powerctl.Set(powerctl.WithColor("red")), powerctl.PlanOptions{})
	if !errors.As(err, &unsupported) || !slices.Equal(unsupported.Things, []string{"shelf-light"}) || unsupported.Capability != powerctl.CapColor {
		t.Errorf("err = %v, want UnsupportedError shelf-light color", err)
	}
	_, err = manager.Plan(context.Background(), "lab-players", powerctl.Set(powerctl.WithLevel("half")), powerctl.PlanOptions{})
	if !errors.As(err, &unsupported) || !slices.Equal(unsupported.Things, []string{"hd225", "ls445", "xt5i"}) || unsupported.Capability != powerctl.CapBrightness {
		t.Errorf("err = %v, want UnsupportedError for all players", err)
	}
}

func TestAuthorizationAllows(t *testing.T) {
	for _, scenario := range []struct {
		authorization         powerctl.Authorization
		never, confirm, force bool
	}{
		{powerctl.Authorization{}, true, false, false},
		{powerctl.Authorization{Confirmed: true}, true, true, false},
		{powerctl.Authorization{Force: true}, true, true, true},
	} {
		got := []bool{
			scenario.authorization.Allows(config.ProtectNever),
			scenario.authorization.Allows(config.ProtectConfirm),
			scenario.authorization.Allows(config.ProtectForce),
		}
		if !slices.Equal(got, []bool{scenario.never, scenario.confirm, scenario.force}) {
			t.Errorf("%+v allows %v", scenario.authorization, got)
		}
	}
}
