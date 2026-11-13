package powerctltest_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

func openController(t *testing.T, driver *powerctltest.Driver, spec config.ControllerSpec, lookup credentials.LookupFunc) powerctl.Controller {
	t.Helper()
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	spec.Type = "fake"
	controller, err := driver.Open(spec, powerctl.DriverEnv{
		Credentials: credentials.New(spec.UsernameEnv, spec.PasswordEnv, lookup),
	})
	if err != nil {
		t.Fatal(err)
	}
	return controller
}

func endpointOf(t *testing.T, controller powerctl.Controller, channel string) powerctl.Endpoint {
	t.Helper()
	endpoint, err := controller.Endpoint(channel)
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func TestRecordsCallsAndState(t *testing.T) {
	recorder := powerctltest.NewRecorder()
	controller := openController(t, powerctltest.NewDriver(recorder), config.ControllerSpec{Name: "c"}, nil)
	endpoint := endpointOf(t, controller, "1")
	ctx := context.Background()

	state, err := endpoint.State(ctx)
	if err != nil || state.On {
		t.Fatalf("zero state expected: %+v %v", state, err)
	}
	if err := endpoint.SetPower(ctx, true); err != nil {
		t.Fatal(err)
	}
	state, _ = endpoint.State(ctx)
	if !state.On {
		t.Fatal("SetPower should update stored state")
	}
	if err := endpoint.(powerctl.Dimmer).SetBrightness(ctx, 40); err != nil {
		t.Fatal(err)
	}
	state, _ = endpoint.State(ctx)
	if state.Brightness == nil || *state.Brightness != 40 {
		t.Fatalf("brightness not stored: %+v", state)
	}
	rgb := powerctl.RGB{R: 1, G: 2, B: 3}
	if err := endpoint.(powerctl.Colorer).SetColor(ctx, rgb); err != nil {
		t.Fatal(err)
	}
	if err := endpoint.(powerctl.ColorTemperer).SetColorTemperature(ctx, 2700); err != nil {
		t.Fatal(err)
	}
	state, _ = endpoint.State(ctx)
	if state.Kelvin == nil || *state.Kelvin != 2700 {
		t.Fatalf("kelvin not stored: %+v", state)
	}

	calls := recorder.Calls()
	methods := []string{"State", "SetPower", "State", "SetBrightness", "State", "SetColor", "SetColorTemperature", "State"}
	if len(calls) != len(methods) {
		t.Fatalf("got %d calls: %+v", len(calls), calls)
	}
	for index, method := range methods {
		if calls[index].Method != method || calls[index].Controller != "c" || calls[index].Channel != "1" {
			t.Fatalf("call %d = %+v, want %s", index, calls[index], method)
		}
	}
	if calls[1].Args[0] != true || calls[3].Args[0] != 40 {
		t.Fatalf("args not recorded: %+v %+v", calls[1], calls[3])
	}

	calls[0].Method = "mutated"
	if recorder.Calls()[0].Method != "State" {
		t.Fatal("Calls must return a copy")
	}
}

func TestSetStateReturned(t *testing.T) {
	recorder := powerctltest.NewRecorder()
	percent := 70
	recorder.SetState("c", "0", powerctl.State{On: true, Brightness: &percent})
	endpoint := endpointOf(t, openController(t, powerctltest.NewDriver(recorder), config.ControllerSpec{Name: "c"}, nil), "0")
	state, err := endpoint.State(context.Background())
	if err != nil || !state.On || *state.Brightness != 70 {
		t.Fatalf("%+v %v", state, err)
	}
}

func TestFail(t *testing.T) {
	recorder := powerctltest.NewRecorder()
	boom := errors.New("boom")
	recorder.Fail("c", "1", boom)
	controller := openController(t, powerctltest.NewDriver(recorder), config.ControllerSpec{Name: "c"}, nil)
	if err := endpointOf(t, controller, "1").SetPower(context.Background(), true); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if err := endpointOf(t, controller, "2").SetPower(context.Background(), true); err != nil {
		t.Fatalf("other channel should succeed: %v", err)
	}
	state, _ := endpointOf(t, controller, "1").State(context.Background())
	if state.On {
		t.Fatal("failed call must not change state")
	}
	if len(recorder.Calls()) != 3 {
		t.Fatalf("failed calls are still recorded: %+v", recorder.Calls())
	}
}

func TestBlockReturnsContextError(t *testing.T) {
	recorder := powerctltest.NewRecorder()
	recorder.Block("c", "1")
	endpoint := endpointOf(t, openController(t, powerctltest.NewDriver(recorder), config.ControllerSpec{Name: "c"}, nil), "1")
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- endpoint.SetPower(ctx, true) }()
	select {
	case err := <-result:
		t.Fatalf("returned before cancel: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not return after cancel")
	}
}

func TestSetDelay(t *testing.T) {
	const delay = 30 * time.Millisecond
	recorder := powerctltest.NewRecorder()
	recorder.SetDelay(delay)
	endpoint := endpointOf(t, openController(t, powerctltest.NewDriver(recorder), config.ControllerSpec{Name: "c"}, nil), "1")
	started := time.Now()
	if err := endpoint.SetPower(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed < delay {
		t.Fatalf("call took %s, want at least %s", elapsed, delay)
	}
	state, err := endpoint.State(context.Background())
	if err != nil || !state.On {
		t.Fatalf("state after delayed SetPower = %+v, %v", state, err)
	}

	recorder.SetDelay(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := endpoint.SetPower(ctx, false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("delayed call with expiring ctx: %v", err)
	}
	recorder.SetDelay(0)
	state, err = endpoint.State(context.Background())
	if err != nil || !state.On {
		t.Fatalf("an aborted SetPower(false) changed state: %+v, %v", state, err)
	}
}

func TestMaxConcurrent(t *testing.T) {
	recorder := powerctltest.NewRecorder()
	recorder.Block("c", "0")
	recorder.Block("c", "1")
	recorder.Block("c", "2")
	recorder.Block("other", "0")
	driver := powerctltest.NewDriver(recorder)
	controller := openController(t, driver, config.ControllerSpec{Name: "c"}, nil)
	other := openController(t, driver, config.ControllerSpec{Name: "other"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	var group sync.WaitGroup
	for _, channel := range []string{"0", "1", "2"} {
		group.Add(1)
		go func() {
			defer group.Done()
			_ = endpointOf(t, controller, channel).SetPower(ctx, true)
		}()
	}
	group.Add(1)
	go func() {
		defer group.Done()
		_ = endpointOf(t, other, "0").SetPower(ctx, true)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for recorder.MaxConcurrent("c") < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	group.Wait()
	if got := recorder.MaxConcurrent("c"); got != 3 {
		t.Fatalf("MaxConcurrent(c) = %d, want 3", got)
	}
	if got := recorder.MaxConcurrent("other"); got != 1 {
		t.Fatalf("MaxConcurrent(other) = %d, want 1", got)
	}
	if got := recorder.MaxConcurrent("never"); got != 0 {
		t.Fatalf("MaxConcurrent(never) = %d, want 0", got)
	}
	if got := recorder.MaxConcurrentOverall(); got != 4 {
		t.Fatalf("MaxConcurrentOverall = %d, want 4", got)
	}

	serial := powerctltest.NewRecorder()
	serialController := openController(t, powerctltest.NewDriver(serial), config.ControllerSpec{Name: "s"}, nil)
	for range 3 {
		if err := endpointOf(t, serialController, "0").SetPower(context.Background(), true); err != nil {
			t.Fatal(err)
		}
	}
	if got := serial.MaxConcurrent("s"); got != 1 {
		t.Fatalf("sequential calls MaxConcurrent = %d, want 1", got)
	}
}

func TestUnsetCredentialRecordsNothing(t *testing.T) {
	recorder := powerctltest.NewRecorder()
	spec := config.ControllerSpec{Name: "c", PasswordEnv: "PCTL_TEST_UNSET"}
	controller := openController(t, powerctltest.NewDriver(recorder), spec, nil)
	endpoint := endpointOf(t, controller, "0")
	var unset credentials.UnsetError
	if err := endpoint.SetPower(context.Background(), true); !errors.As(err, &unset) || unset.Variable != "PCTL_TEST_UNSET" {
		t.Fatalf("got %v", err)
	}
	if _, err := endpoint.State(context.Background()); !errors.As(err, &unset) {
		t.Fatalf("State: %v", err)
	}
	if len(recorder.Calls()) != 0 || recorder.MaxConcurrent("c") != 0 {
		t.Fatalf("nothing should be recorded: %+v", recorder.Calls())
	}

	set := openController(t, powerctltest.NewDriver(recorder), spec, func(string) (string, bool) { return "x", true })
	if err := endpointOf(t, set, "0").SetPower(context.Background(), true); err != nil {
		t.Fatal(err)
	}
}

func TestOptionalInterfaces(t *testing.T) {
	recorder := powerctltest.NewRecorder()
	plain := openController(t, powerctltest.NewDriver(recorder), config.ControllerSpec{Name: "c"}, nil)
	if _, ok := plain.(powerctl.PowerBatcher); ok {
		t.Fatal("plain controller must not batch")
	}
	if _, ok := endpointOf(t, plain, "0").(powerctl.Cycler); ok {
		t.Fatal("plain endpoint must not cycle natively")
	}

	rich := openController(t, powerctltest.NewDriver(recorder, powerctltest.WithBatching(), powerctltest.WithNativeCycle()), config.ControllerSpec{Name: "r"}, nil)
	batcher, ok := rich.(powerctl.PowerBatcher)
	if !ok {
		t.Fatal("expected PowerBatcher")
	}
	cycler, ok := endpointOf(t, rich, "0").(powerctl.Cycler)
	if !ok {
		t.Fatal("expected Cycler")
	}
	if err := cycler.Cycle(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	recorder.Fail("r", "b", errors.New("bad"))
	results := batcher.SetPowerMany(context.Background(), []string{"a", "b"}, true)
	if results["a"] != nil || results["b"] == nil {
		t.Fatalf("results = %v", results)
	}
	calls := recorder.Calls()
	if calls[0].Method != "Cycle" || calls[0].Args[0] != time.Duration(0) {
		t.Fatalf("%+v", calls[0])
	}
	if calls[1].Method != "SetPowerMany" || calls[1].Controller != "r" {
		t.Fatalf("%+v", calls[1])
	}
	state, _ := endpointOf(t, rich, "a").State(context.Background())
	if !state.On {
		t.Fatal("batched success should update state")
	}
}

func TestDriverContract(t *testing.T) {
	driver := powerctltest.NewDriver(powerctltest.NewRecorder())
	if driver.Type() != "fake" || powerctltest.NewDriver(powerctltest.NewRecorder(), powerctltest.WithTypeName("x")).Type() != "x" {
		t.Fatal("type names")
	}
	spec := config.ControllerSpec{Name: "c"}
	if channel, err := driver.NormalizeChannel(spec, ""); err != nil || channel != "0" {
		t.Fatalf("%q %v", channel, err)
	}
	if channel, _ := driver.NormalizeChannel(spec, "3"); channel != "3" {
		t.Fatalf("%q", channel)
	}
	if got := driver.Capabilities(spec, "0").Names(); len(got) != 2 || got[0] != "power" || got[1] != "cycle" {
		t.Fatalf("default capabilities = %v", got)
	}
	spec.Capabilities = []string{"brightness", "color"}
	if got := driver.Capabilities(spec, "0").Names(); len(got) != 3 || got[0] != "cycle" {
		t.Fatalf("capabilities = %v", got)
	}
	if err := driver.ValidateController(spec); err != nil {
		t.Fatal(err)
	}
	spec.Capabilities = []string{"bogus"}
	if err := driver.ValidateController(spec); err == nil {
		t.Fatal("expected error for bogus capability")
	}
}

func TestClock(t *testing.T) {
	clock := &powerctltest.Clock{}
	if err := clock.Sleep(context.Background(), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := clock.Sleep(context.Background(), time.Second); err != nil {
		t.Fatal(err)
	}
	sleeps := clock.Sleeps()
	if len(sleeps) != 2 || sleeps[0] != 5*time.Second || sleeps[1] != time.Second {
		t.Fatalf("%v", sleeps)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := clock.Sleep(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if len(clock.Sleeps()) != 2 {
		t.Fatal("cancelled sleep must not be recorded")
	}
}
