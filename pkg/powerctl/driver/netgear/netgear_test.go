package netgear

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	gonetgear "github.com/gherlein/go-netgear/pkg/netgear"
)

type fakeClient struct {
	mutex         sync.Mutex
	calls         []string
	authenticated bool
	failures      map[string][]error
	updates       [][]gonetgear.POEPortUpdate
	settings      gonetgear.POEPortSettings
	status        gonetgear.POEPortStatus
	allStatus     []gonetgear.POEPortStatus
}

func (f *fakeClient) record(call string) error {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.calls = append(f.calls, call)
	if queue := f.failures[call]; len(queue) > 0 {
		f.failures[call] = queue[1:]
		return queue[0]
	}
	return nil
}

func (f *fakeClient) recorded() []string {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeClient) IsAuthenticated() bool { return f.authenticated }

func (f *fakeClient) Login(_ context.Context, password string) error {
	f.authenticated = true
	return f.record("Login(" + password + ")")
}

func (f *fakeClient) EnablePort(_ context.Context, port int) error {
	return f.record(fmt.Sprintf("EnablePort(%d)", port))
}

func (f *fakeClient) DisablePort(_ context.Context, port int) error {
	return f.record(fmt.Sprintf("DisablePort(%d)", port))
}

func (f *fakeClient) CyclePower(_ context.Context, ports ...int) error {
	return f.record(fmt.Sprintf("CyclePower(%v)", ports))
}

func (f *fakeClient) PortStatus(_ context.Context, port int) (*gonetgear.POEPortStatus, error) {
	if err := f.record(fmt.Sprintf("PortStatus(%d)", port)); err != nil {
		return nil, err
	}
	status := f.status
	return &status, nil
}

func (f *fakeClient) PortSettings(_ context.Context, port int) (*gonetgear.POEPortSettings, error) {
	if err := f.record(fmt.Sprintf("PortSettings(%d)", port)); err != nil {
		return nil, err
	}
	settings := f.settings
	return &settings, nil
}

func (f *fakeClient) UpdatePorts(_ context.Context, updates ...gonetgear.POEPortUpdate) error {
	f.mutex.Lock()
	f.updates = append(f.updates, updates)
	f.mutex.Unlock()
	return f.record("UpdatePorts")
}

func (f *fakeClient) Model() string { return "" }

func (f *fakeClient) AllStatus(context.Context) ([]gonetgear.POEPortStatus, error) {
	return f.allStatus, f.record("AllStatus")
}

type fakeClock struct{ slept []time.Duration }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.slept = append(c.slept, d)
	return nil
}

type harness struct {
	client       *fakeClient
	factoryCalls int
	factoryErr   error
	clock        *fakeClock
	controller   powerctl.Controller
}

const harnessTimeout = 7 * time.Second

func newHarness(t *testing.T, lookup credentials.LookupFunc) *harness {
	t.Helper()
	h := &harness{client: &fakeClient{failures: map[string][]error{}}, clock: &fakeClock{}}
	factory := func(address, cacheDir string, timeout time.Duration) (poeClient, error) {
		h.factoryCalls++
		if address != "10.0.0.2" || cacheDir != "/cache" || timeout != harnessTimeout {
			t.Errorf("factory(%q, %q, %s)", address, cacheDir, timeout)
		}
		if h.factoryErr != nil {
			return nil, h.factoryErr
		}
		return h.client, nil
	}
	spec := config.ControllerSpec{Name: "sw", Address: "10.0.0.2", PasswordEnv: "SW_PASSWORD"}
	controller, err := newDriverWithFactory(factory).Open(spec, powerctl.DriverEnv{
		Credentials: credentials.New("", "SW_PASSWORD", lookup),
		Clock:       h.clock,
		CacheDir:    "/cache",
		Timeout:     harnessTimeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.controller = controller
	return h
}

func passwordLookup(name string) (string, bool) {
	if name == "SW_PASSWORD" {
		return "secret", true
	}
	return "", false
}

func endpointOf(t *testing.T, controller powerctl.Controller, channel string) powerctl.Endpoint {
	t.Helper()
	endpoint, err := controller.Endpoint(channel)
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func TestNetgearValidation(t *testing.T) {
	driver := Driver{}
	if driver.Type() != "netgear" {
		t.Fatalf("Type = %q", driver.Type())
	}
	valid := config.ControllerSpec{Name: "sw", Address: "10.0.0.2", PasswordEnv: "SW_PASSWORD"}
	if err := driver.ValidateController(valid); err != nil {
		t.Fatal(err)
	}

	invalid := map[string]struct {
		spec config.ControllerSpec
		want string
	}{
		"no password_env": {config.ControllerSpec{Name: "sw", Address: "x"}, "password_env"},
		"no address":      {config.ControllerSpec{Name: "sw", PasswordEnv: "P"}, "address"},
		"capabilities":    {config.ControllerSpec{Name: "sw", Address: "x", PasswordEnv: "P", Capabilities: []string{"power"}}, "capabilities"},
		"username_env":    {config.ControllerSpec{Name: "sw", Address: "x", PasswordEnv: "P", UsernameEnv: "U"}, "username_env"},
		"generation":      {config.ControllerSpec{Name: "sw", Address: "x", PasswordEnv: "P", Generation: "2"}, "generation"},
		"url_scheme":      {config.ControllerSpec{Name: "sw", Address: "x", PasswordEnv: "P", URLScheme: "name"}, "url_scheme"},
	}
	for label, c := range invalid {
		err := driver.ValidateController(c.spec)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), `"sw"`) {
			t.Errorf("%s: error = %v, want it to name %q and the controller", label, err, c.want)
		}
	}

	for _, bad := range []string{"", "0", "-1", "abc", "1.5"} {
		if _, err := driver.NormalizeChannel(valid, bad); err == nil || !strings.Contains(err.Error(), "channel") {
			t.Errorf("NormalizeChannel(%q) error = %v", bad, err)
		}
	}
	normalized, err := driver.NormalizeChannel(valid, "2")
	if err != nil || normalized != "2" {
		t.Errorf("NormalizeChannel(2) = %q, %v", normalized, err)
	}

	want := powerctl.NewCapabilitySet(powerctl.CapPower, powerctl.CapCycle)
	if got := driver.Capabilities(valid, "2"); got != want {
		t.Errorf("Capabilities = %v, want %v", got.Names(), want.Names())
	}
}

func TestNetgearLazyLoginAndRetry(t *testing.T) {
	h := newHarness(t, passwordLookup)
	if h.factoryCalls != 0 {
		t.Fatal("Open called the factory")
	}
	first := endpointOf(t, h.controller, "2")
	second := endpointOf(t, h.controller, "3")
	if h.factoryCalls != 0 {
		t.Fatal("Endpoint called the factory")
	}
	if err := first.SetPower(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if err := second.SetPower(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if h.factoryCalls != 1 {
		t.Errorf("factory called %d times, want 1", h.factoryCalls)
	}
	want := []string{"Login(secret)", "DisablePort(2)", "DisablePort(3)"}
	if got := h.client.recorded(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}

	t.Run("already authenticated skips login", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.authenticated = true
		if err := endpointOf(t, h.controller, "2").SetPower(context.Background(), true); err != nil {
			t.Fatal(err)
		}
		if got := h.client.recorded(); !reflect.DeepEqual(got, []string{"EnablePort(2)"}) {
			t.Errorf("calls = %v", got)
		}
	})

	t.Run("expired session retries once", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.authenticated = true
		h.client.failures["DisablePort(2)"] = []error{gonetgear.ErrSessionExpired}
		if err := endpointOf(t, h.controller, "2").SetPower(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		want := []string{"DisablePort(2)", "Login(secret)", "DisablePort(2)"}
		if got := h.client.recorded(); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %v, want %v", got, want)
		}
	})

	t.Run("expired twice fails", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.authenticated = true
		h.client.failures["DisablePort(2)"] = []error{gonetgear.ErrSessionExpired, gonetgear.ErrSessionExpired}
		err := endpointOf(t, h.controller, "2").SetPower(context.Background(), false)
		if !errors.Is(err, gonetgear.ErrSessionExpired) {
			t.Fatalf("error = %v", err)
		}
		want := []string{"DisablePort(2)", "Login(secret)", "DisablePort(2)"}
		if got := h.client.recorded(); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %v, want %v", got, want)
		}
	})

	t.Run("unset password", func(t *testing.T) {
		h := newHarness(t, func(string) (string, bool) { return "", false })
		err := endpointOf(t, h.controller, "2").SetPower(context.Background(), false)
		if err == nil || !strings.Contains(err.Error(), "SW_PASSWORD") {
			t.Fatalf("error = %v, want it to name SW_PASSWORD", err)
		}
		if h.factoryCalls != 0 {
			t.Errorf("factory called %d times with no password", h.factoryCalls)
		}
	})
}

func TestNetgearOperations(t *testing.T) {
	ctx := context.Background()

	t.Run("power and state", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.authenticated = true
		h.client.settings = gonetgear.POEPortSettings{PortID: 2, Enabled: true}
		h.client.status = gonetgear.POEPortStatus{PortID: 2, PowerW: 4.5}
		endpoint := endpointOf(t, h.controller, "2")
		if err := endpoint.SetPower(ctx, false); err != nil {
			t.Fatal(err)
		}
		state, err := endpoint.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !state.On || state.PowerW == nil || *state.PowerW != 4.5 {
			t.Errorf("state = %+v", state)
		}
		want := []string{"DisablePort(2)", "PortSettings(2)", "PortStatus(2)"}
		if got := h.client.recorded(); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %v, want %v", got, want)
		}
	})

	t.Run("native cycle", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.authenticated = true
		cycler := endpointOf(t, h.controller, "2").(powerctl.Cycler)
		if err := cycler.Cycle(ctx, 0); err != nil {
			t.Fatal(err)
		}
		if got := h.client.recorded(); !reflect.DeepEqual(got, []string{"CyclePower([2])"}) {
			t.Errorf("calls = %v", got)
		}
	})

	t.Run("timed cycle", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.authenticated = true
		cycler := endpointOf(t, h.controller, "2").(powerctl.Cycler)
		if err := cycler.Cycle(ctx, 3*time.Second); err != nil {
			t.Fatal(err)
		}
		want := []string{"DisablePort(2)", "EnablePort(2)"}
		if got := h.client.recorded(); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %v, want %v", got, want)
		}
		if !reflect.DeepEqual(h.clock.slept, []time.Duration{3 * time.Second}) {
			t.Errorf("slept = %v", h.clock.slept)
		}
	})

	t.Run("timed cycle re-enable failure says the port was left disabled", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.authenticated = true
		h.client.failures["EnablePort(2)"] = []error{errors.New("boom")}
		err := endpointOf(t, h.controller, "2").(powerctl.Cycler).Cycle(ctx, 3*time.Second)
		if err == nil || !strings.Contains(err.Error(), "left disabled") || !strings.Contains(err.Error(), "boom") {
			t.Errorf("error = %v, want it to say port 2 was left disabled", err)
		}
	})

	t.Run("batch", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.authenticated = true
		batcher := h.controller.(powerctl.PowerBatcher)
		results := batcher.SetPowerMany(ctx, []string{"2", "3"}, true)
		if len(results) != 2 || results["2"] != nil || results["3"] != nil {
			t.Fatalf("results = %v", results)
		}
		if len(h.client.updates) != 1 || len(h.client.updates[0]) != 2 {
			t.Fatalf("updates = %v", h.client.updates)
		}
		for index, port := range []int{2, 3} {
			update := h.client.updates[0][index]
			if update.PortID != port || update.Enabled == nil || !*update.Enabled {
				t.Errorf("update %d = %+v", index, update)
			}
		}
	})

	t.Run("batch construction failure builds the client once", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.factoryErr = errors.New("no route to host")
		results := h.controller.(powerctl.PowerBatcher).SetPowerMany(ctx, []string{"2", "3", "4"}, false)
		if h.factoryCalls != 1 {
			t.Errorf("factory called %d times, want 1", h.factoryCalls)
		}
		for _, channel := range []string{"2", "3", "4"} {
			if err := results[channel]; err == nil || !strings.Contains(err.Error(), "no route to host") {
				t.Errorf("result %s = %v, want the construction error", channel, err)
			}
		}
	})

	t.Run("batch failure is reported per channel", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.authenticated = true
		h.client.failures["UpdatePorts"] = []error{errors.New("boom")}
		results := h.controller.(powerctl.PowerBatcher).SetPowerMany(ctx, []string{"2", "3"}, false)
		if results["2"] == nil || results["3"] == nil {
			t.Errorf("results = %v", results)
		}
	})
}

func portsOf(ports ...int) []gonetgear.POEPortStatus {
	statuses := make([]gonetgear.POEPortStatus, len(ports))
	for index, port := range ports {
		statuses[index] = gonetgear.POEPortStatus{PortID: port}
	}
	return statuses
}

func TestNetgearCheck(t *testing.T) {
	ctx := context.Background()
	t.Run("logs in and finds every port", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.allStatus = portsOf(1, 2, 3, 4)
		if err := h.controller.(powerctl.Checker).Check(ctx, []string{"2", "4"}); err != nil {
			t.Fatal(err)
		}
		if got := h.client.recorded(); !reflect.DeepEqual(got, []string{"Login(secret)", "AllStatus"}) {
			t.Errorf("calls = %v", got)
		}
	})
	t.Run("missing port is named", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.allStatus = portsOf(1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
		err := h.controller.(powerctl.Checker).Check(ctx, []string{"3", "11", "12"})
		if err == nil || !strings.Contains(err.Error(), "port 11") || !strings.Contains(err.Error(), "port 12") || strings.Contains(err.Error(), "port 3,") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("login failure", func(t *testing.T) {
		h := newHarness(t, passwordLookup)
		h.client.failures["Login(secret)"] = []error{errors.New("bad password")}
		err := h.controller.(powerctl.Checker).Check(ctx, []string{"1"})
		if err == nil || !strings.Contains(err.Error(), "bad password") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("unset password names the variable", func(t *testing.T) {
		h := newHarness(t, func(string) (string, bool) { return "", false })
		err := h.controller.(powerctl.Checker).Check(ctx, []string{"1"})
		if err == nil || !strings.Contains(err.Error(), "SW_PASSWORD") {
			t.Errorf("error = %v", err)
		}
	})
}
