package powerctl_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

const callDelay = 20 * time.Millisecond

func do(t *testing.T, manager *powerctl.Manager, target string, action powerctl.Action, auth powerctl.Authorization) powerctl.Report {
	t.Helper()
	report, err := manager.Do(context.Background(), target, action, auth)
	if err != nil {
		t.Fatalf("Do(%s, %s): %v", target, action, err)
	}
	return report
}

func resultFor(t *testing.T, report powerctl.Report, thing string) powerctl.Result {
	t.Helper()
	for _, result := range report.Results {
		if result.Thing == thing {
			return result
		}
	}
	t.Fatalf("no result for %s in %+v", thing, report.Results)
	return powerctl.Result{}
}

func assertStatuses(t *testing.T, report powerctl.Report, want map[string]powerctl.ResultStatus) {
	t.Helper()
	if len(report.Results) != len(want) {
		t.Errorf("%d results, want %d: %+v", len(report.Results), len(want), report.Results)
	}
	for thing, status := range want {
		if result := resultFor(t, report, thing); result.Status != status {
			t.Errorf("%s: status %s (err %v), want %s", thing, result.Status, result.Err, status)
		}
	}
}

func callsOf(recorder *powerctltest.Recorder, method string) []powerctltest.Call {
	var matching []powerctltest.Call
	for _, call := range recorder.Calls() {
		if call.Method == method {
			matching = append(matching, call)
		}
	}
	return matching
}

func methods(calls []powerctltest.Call) []string {
	names := make([]string, len(calls))
	for index, call := range calls {
		names[index] = call.Method
	}
	return names
}

func TestExecuteFanOutAndSerialization(t *testing.T) {
	manager, recorder := newFakeManager(t)
	recorder.SetDelay(callDelay)
	report := do(t, manager, "lab-players", powerctl.Off(), powerctl.Authorization{})

	wantThings := []string{"hd225", "ls445", "xt5i"}
	wantLocations := []string{"tswitch1:3", "tswitch16:11", "tswitch1:2"}
	for index, result := range report.Results {
		if result.Thing != wantThings[index] || result.Location != wantLocations[index] ||
			result.Operation != "off" || result.Status != powerctl.StatusOK || result.Err != nil {
			t.Errorf("result %d = %+v, want %s at %s off ok", index, result, wantThings[index], wantLocations[index])
		}
	}
	if len(report.Results) != len(wantThings) {
		t.Fatalf("%d results, want %d", len(report.Results), len(wantThings))
	}
	if code := report.ExitCode(); code != powerctl.ExitOK {
		t.Errorf("ExitCode = %d, want %d", code, powerctl.ExitOK)
	}

	var channels []string
	for _, call := range callsOf(recorder, "SetPower") {
		if !reflect.DeepEqual(call.Args, []any{false}) {
			t.Errorf("call %+v, want SetPower(false)", call)
		}
		channels = append(channels, call.Controller+":"+call.Channel)
	}
	slices.Sort(channels)
	if want := []string{"tswitch16:11", "tswitch1:2", "tswitch1:3"}; !slices.Equal(channels, want) {
		t.Errorf("SetPower channels %v, want %v", channels, want)
	}
	if got := recorder.MaxConcurrent("tswitch1"); got != 1 {
		t.Errorf("MaxConcurrent(tswitch1) = %d, want 1", got)
	}
	if got := recorder.MaxConcurrentOverall(); got < 2 {
		t.Errorf("MaxConcurrentOverall = %d, want at least 2 (different controllers in parallel)", got)
	}
}

func TestExecuteBatching(t *testing.T) {
	manager, recorder := newFakeManagerWithDriver(t, []powerctltest.DriverOption{powerctltest.WithBatching()})
	report := do(t, manager, "lab-players", powerctl.Off(), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"hd225": powerctl.StatusOK, "ls445": powerctl.StatusOK, "xt5i": powerctl.StatusOK})

	batches := callsOf(recorder, "SetPowerMany")
	if len(batches) != 1 || batches[0].Controller != "tswitch1" {
		t.Fatalf("SetPowerMany calls %+v, want one on tswitch1", batches)
	}
	batchChannels := slices.Clone(batches[0].Args[0].([]string))
	slices.Sort(batchChannels)
	if !slices.Equal(batchChannels, []string{"2", "3"}) || batches[0].Args[1] != false {
		t.Errorf("SetPowerMany args %v, want [2 3] false", batches[0].Args)
	}
	singles := callsOf(recorder, "SetPower")
	if len(singles) != 1 || singles[0].Controller != "tswitch16" || singles[0].Channel != "11" {
		t.Errorf("SetPower calls %+v, want one on tswitch16:11", singles)
	}

	failing, failingRecorder := newFakeManagerWithDriver(t, []powerctltest.DriverOption{powerctltest.WithBatching()})
	injected := errors.New("port 3 refused")
	failingRecorder.Fail("tswitch1", "3", injected)
	report = do(t, failing, "lab-players", powerctl.Off(), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"hd225": powerctl.StatusFailed, "ls445": powerctl.StatusOK, "xt5i": powerctl.StatusOK})
	if err := resultFor(t, report, "hd225").Err; !errors.Is(err, injected) {
		t.Errorf("hd225 err = %v, want %v", err, injected)
	}
	if code := report.ExitCode(); code != powerctl.ExitFailure {
		t.Errorf("ExitCode = %d, want %d", code, powerctl.ExitFailure)
	}
}

func TestExecuteCycle(t *testing.T) {
	clock := &powerctltest.Clock{}
	manager, recorder := newFakeManager(t, powerctl.WithClock(clock))
	report := do(t, manager, "xt5i", powerctl.Cycle(0), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"xt5i": powerctl.StatusOK})
	if got := resultFor(t, report, "xt5i").Operation; got != "cycle" {
		t.Errorf("Operation = %q, want cycle", got)
	}
	calls := recorder.Calls()
	if len(calls) != 2 || !reflect.DeepEqual(calls[0].Args, []any{false}) || !reflect.DeepEqual(calls[1].Args, []any{true}) ||
		calls[0].Method != "SetPower" || calls[1].Method != "SetPower" {
		t.Errorf("calls %+v, want SetPower(false) then SetPower(true)", calls)
	}
	if sleeps := clock.Sleeps(); !slices.Equal(sleeps, []time.Duration{powerctl.DefaultCycleOffTime}) {
		t.Errorf("sleeps %v, want [5s]", sleeps)
	}

	do(t, manager, "xt5i", powerctl.Cycle(10*time.Second), powerctl.Authorization{})
	if sleeps := clock.Sleeps(); !slices.Equal(sleeps, []time.Duration{powerctl.DefaultCycleOffTime, 10 * time.Second}) {
		t.Errorf("sleeps %v, want [5s 10s]", sleeps)
	}

	nativeClock := &powerctltest.Clock{}
	native, nativeRecorder := newFakeManagerWithDriver(t, []powerctltest.DriverOption{powerctltest.WithNativeCycle()}, powerctl.WithClock(nativeClock))
	report = do(t, native, "xt5i", powerctl.Cycle(0), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"xt5i": powerctl.StatusOK})
	calls = nativeRecorder.Calls()
	if len(calls) != 1 || calls[0].Method != "Cycle" || !reflect.DeepEqual(calls[0].Args, []any{time.Duration(0)}) {
		t.Errorf("calls %+v, want one Cycle(0)", calls)
	}
	if sleeps := nativeClock.Sleeps(); len(sleeps) != 0 {
		t.Errorf("native cycle slept %v", sleeps)
	}
}

func TestExecuteProtection(t *testing.T) {
	manager, recorder := newFakeManager(t)
	report := do(t, manager, "ai-rack", powerctl.Off(), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"dgx2": powerctl.StatusRefused, "rack-fan": powerctl.StatusOK})
	if resultFor(t, report, "dgx2").Err == nil {
		t.Errorf("refused result has no error")
	}
	if code := report.ExitCode(); code != powerctl.ExitRefused {
		t.Errorf("ExitCode = %d, want %d", code, powerctl.ExitRefused)
	}
	for _, call := range recorder.Calls() {
		if call.Controller == "shelly-dgx2" {
			t.Errorf("refused thing was called: %+v", call)
		}
	}

	report = do(t, manager, "ai-rack", powerctl.Off(), powerctl.Authorization{Confirmed: true})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"dgx2": powerctl.StatusOK, "rack-fan": powerctl.StatusOK})

	report = do(t, manager, "fuse", powerctl.Off(), powerctl.Authorization{Confirmed: true})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"fuse": powerctl.StatusRefused})
	report = do(t, manager, "fuse", powerctl.Off(), powerctl.Authorization{Force: true})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"fuse": powerctl.StatusOK})

	report = do(t, manager, "fuse", powerctl.On(), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"fuse": powerctl.StatusOK})

	recorder.Fail("pro4pm-rack", "2", errors.New("relay stuck"))
	report = do(t, manager, "ai-rack", powerctl.Off(), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"dgx2": powerctl.StatusRefused, "rack-fan": powerctl.StatusFailed})
	if code := report.ExitCode(); code != powerctl.ExitFailure {
		t.Errorf("refused plus failed ExitCode = %d, want %d", code, powerctl.ExitFailure)
	}
}

func TestExecuteFailures(t *testing.T) {
	manager, recorder := newFakeManager(t)
	injected := errors.New("port 3 refused")
	recorder.Fail("tswitch1", "3", injected)
	report := do(t, manager, "lab-players", powerctl.On(), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"hd225": powerctl.StatusFailed, "ls445": powerctl.StatusOK, "xt5i": powerctl.StatusOK})
	if err := resultFor(t, report, "hd225").Err; !errors.Is(err, injected) {
		t.Errorf("hd225 err = %v, want %v", err, injected)
	}
	if code := report.ExitCode(); code != powerctl.ExitFailure {
		t.Errorf("ExitCode = %d, want %d", code, powerctl.ExitFailure)
	}

	timing, timingRecorder := newFakeManager(t, powerctl.WithTimeout(50*time.Millisecond))
	timingRecorder.Block("tswitch16", "11")
	started := time.Now()
	report = do(t, timing, "lab-players", powerctl.On(), powerctl.Authorization{})
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("Do took %s with a blocked device, want under 1s", elapsed)
	}
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"hd225": powerctl.StatusOK, "ls445": powerctl.StatusFailed, "xt5i": powerctl.StatusOK})
	if err := resultFor(t, report, "ls445").Err; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ls445 err = %v, want DeadlineExceeded", err)
	}

	unset, _ := newFakeManager(t, powerctl.WithLookup(lookupNothing))
	report = do(t, unset, "lab-players", powerctl.On(), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"hd225": powerctl.StatusOK, "ls445": powerctl.StatusFailed, "xt5i": powerctl.StatusOK})
	if err := resultFor(t, report, "ls445").Err; err == nil || !strings.Contains(err.Error(), unsetVariable) {
		t.Errorf("ls445 err = %v, want it to name %s", err, unsetVariable)
	}

	cancelledManager, cancelledRecorder := newFakeManager(t)
	plan := planOf(t, cancelledManager, "lab-players", powerctl.Off(), false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report = cancelledManager.Execute(ctx, plan, powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"hd225": powerctl.StatusSkipped, "ls445": powerctl.StatusSkipped, "xt5i": powerctl.StatusSkipped})
	if calls := cancelledRecorder.Calls(); len(calls) != 0 {
		t.Errorf("cancelled execution made calls %+v", calls)
	}
	if code := report.ExitCode(); code != powerctl.ExitFailure {
		t.Errorf("all-skipped ExitCode = %d, want %d", code, powerctl.ExitFailure)
	}
}

func TestExecutePlanningErrors(t *testing.T) {
	manager, recorder := newFakeManager(t)
	recorder.Fail("shelly-dgx2", "0", errors.New("unreachable"))
	report := do(t, manager, "dgx2", powerctl.Toggle(), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"dgx2": powerctl.StatusFailed})
	if code := report.ExitCode(); code != powerctl.ExitFailure {
		t.Errorf("ExitCode = %d, want %d", code, powerctl.ExitFailure)
	}

	_, err := manager.Do(context.Background(), "nope", powerctl.Off(), powerctl.Authorization{})
	var unknown *powerctl.UnknownTargetError
	if !errors.As(err, &unknown) {
		t.Errorf("err = %v, want UnknownTargetError", err)
	}
	report, err = manager.Do(context.Background(), "xt5i", powerctl.Set(powerctl.WithLevel("half")), powerctl.Authorization{})
	var unsupported *powerctl.UnsupportedError
	if !errors.As(err, &unsupported) || len(report.Results) != 0 {
		t.Errorf("Do = %+v, %v, want UnsupportedError and an empty report", report, err)
	}
}

func TestExecutePreconditions(t *testing.T) {
	manager, _ := newFakeManager(t)
	expectPanic := func(name string, plan *powerctl.Plan) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: Execute did not panic", name)
			}
		}()
		manager.Execute(context.Background(), plan, powerctl.Authorization{})
	}
	expectPanic("unresolved toggle", planOf(t, manager, "xt5i", powerctl.Toggle(), false))
	expectPanic("relative level", planOf(t, manager, "desk-lamp", powerctl.Set(powerctl.WithLevel("+10%")), false))
}

func TestExecuteSetAndStatus(t *testing.T) {
	manager, recorder := newFakeManager(t)
	report := do(t, manager, "desk-lamp", powerctl.Set(powerctl.WithLevel("30%"), powerctl.WithColor("warm")), powerctl.Authorization{})
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"desk-lamp": powerctl.StatusOK})
	if got := resultFor(t, report, "desk-lamp").Operation; got != "30% 2700K" {
		t.Errorf("Operation = %q, want 30%% 2700K", got)
	}
	calls := recorder.Calls()
	if !slices.Equal(methods(calls), []string{"SetBrightness", "SetColorTemperature"}) ||
		!reflect.DeepEqual(calls[0].Args, []any{30}) || !reflect.DeepEqual(calls[1].Args, []any{2700}) {
		t.Errorf("calls %+v, want SetBrightness(30) then SetColorTemperature(2700)", calls)
	}

	colorManager, colorRecorder := newFakeManager(t)
	do(t, colorManager, "desk-lamp", powerctl.Set(powerctl.WithColor("red")), powerctl.Authorization{})
	calls = colorRecorder.Calls()
	if len(calls) != 1 || calls[0].Method != "SetColor" || !reflect.DeepEqual(calls[0].Args, []any{powerctl.RGB{R: 255}}) {
		t.Errorf("calls %+v, want SetColor(255,0,0)", calls)
	}

	statusManager, statusRecorder := newFakeManager(t)
	brightness := 40
	statusRecorder.SetState("desk-lamp", "0", powerctl.State{On: true, Brightness: &brightness})
	statusRecorder.SetState("tswitch1", "2", powerctl.State{On: true})
	report, err := statusManager.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(report.Results) != len(statusManager.Things()) {
		t.Errorf("%d results, want one per thing (%d)", len(report.Results), len(statusManager.Things()))
	}
	for _, result := range report.Results {
		if result.Status != powerctl.StatusOK || result.State == nil || result.Operation != "status" {
			t.Errorf("status result %+v", result)
		}
	}
	lamp := resultFor(t, report, "desk-lamp")
	if lamp.State == nil || !lamp.State.On || lamp.State.Brightness == nil || *lamp.State.Brightness != brightness {
		t.Errorf("desk-lamp state %+v", lamp.State)
	}
	if xt5i := resultFor(t, report, "xt5i"); xt5i.State == nil || !xt5i.State.On {
		t.Errorf("xt5i state %+v", xt5i.State)
	}
	if hd225 := resultFor(t, report, "hd225"); hd225.State == nil || hd225.State.On {
		t.Errorf("hd225 state %+v", hd225.State)
	}

	report, err = statusManager.Status(context.Background(), "lab-players")
	if err != nil {
		t.Fatalf("Status(lab-players): %v", err)
	}
	assertStatuses(t, report, map[string]powerctl.ResultStatus{"hd225": powerctl.StatusOK, "ls445": powerctl.StatusOK, "xt5i": powerctl.StatusOK})

	if _, err := statusManager.Status(context.Background(), "nope"); err == nil {
		t.Errorf("Status(nope) returned no error")
	}
}
