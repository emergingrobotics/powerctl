// Package powerctltest provides a recording fake driver used to test the
// Manager and CLI without devices.
package powerctltest

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
)

const defaultTypeName = "fake"

// Call is one recorded endpoint call. SetPowerMany is recorded with an empty
// Channel and Args of the channel slice and the requested power.
type Call struct {
	Controller, Channel, Method string
	Args                        []any
}

type channelKey struct{ controller, channel string }

// Recorder is shared by every controller a fake Driver opens and is safe for
// concurrent use.
type Recorder struct {
	mutex         sync.Mutex
	calls         []Call
	states        map[channelKey]powerctl.State
	failures      map[channelKey]error
	blocked       map[channelKey]bool
	inFlight      map[string]int
	maxConcurrent map[string]int
	totalInFlight int
	maxOverall    int
	delay         time.Duration
	opens         map[string]int
	lastDriverEnv map[string]powerctl.DriverEnv
}

func NewRecorder() *Recorder {
	return &Recorder{
		states:        map[channelKey]powerctl.State{},
		failures:      map[channelKey]error{},
		blocked:       map[channelKey]bool{},
		inFlight:      map[string]int{},
		maxConcurrent: map[string]int{},
		opens:         map[string]int{},
		lastDriverEnv: map[string]powerctl.DriverEnv{},
	}
}

// Opens is how many times the controller was opened.
func (r *Recorder) Opens(controller string) int {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.opens[controller]
}

// LastDriverEnv is the DriverEnv the controller was most recently opened with.
func (r *Recorder) LastDriverEnv(controller string) powerctl.DriverEnv {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.lastDriverEnv[controller]
}

func (r *Recorder) recordOpen(controller string, driverEnv powerctl.DriverEnv) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.opens[controller]++
	r.lastDriverEnv[controller] = driverEnv
}

func (r *Recorder) Calls() []Call {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return append([]Call(nil), r.calls...)
}

func (r *Recorder) SetState(controller, channel string, state powerctl.State) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.states[channelKey{controller, channel}] = state
}

func (r *Recorder) Fail(controller, channel string, err error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.failures[channelKey{controller, channel}] = err
}

// Block makes every call on the channel wait for its context to end.
func (r *Recorder) Block(controller, channel string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.blocked[channelKey{controller, channel}] = true
}

// SetDelay makes every later recorded call take d, or until its context ends,
// so concurrent calls genuinely overlap in tests.
func (r *Recorder) SetDelay(d time.Duration) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.delay = d
}

// MaxConcurrentOverall is the highest number of calls simultaneously in
// flight across all controllers.
func (r *Recorder) MaxConcurrentOverall() int {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.maxOverall
}

// MaxConcurrent is the highest number of calls simultaneously in flight on the controller.
func (r *Recorder) MaxConcurrent(controller string) int {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.maxConcurrent[controller]
}

// begin records the call and marks it in flight; the returned function ends it.
func (r *Recorder) begin(call Call) (end func()) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.calls = append(r.calls, call)
	r.inFlight[call.Controller]++
	if r.inFlight[call.Controller] > r.maxConcurrent[call.Controller] {
		r.maxConcurrent[call.Controller] = r.inFlight[call.Controller]
	}
	r.totalInFlight++
	r.maxOverall = max(r.maxOverall, r.totalInFlight)
	return func() {
		r.mutex.Lock()
		defer r.mutex.Unlock()
		r.inFlight[call.Controller]--
		r.totalInFlight--
	}
}

// outcome waits out the delay, waits if the channel is blocked, then returns
// its configured failure.
func (r *Recorder) outcome(ctx context.Context, controller, channel string) error {
	r.mutex.Lock()
	key := channelKey{controller, channel}
	blocked := r.blocked[key]
	failure := r.failures[key]
	delay := r.delay
	r.mutex.Unlock()
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	if blocked {
		<-ctx.Done()
		return ctx.Err()
	}
	return failure
}

func (r *Recorder) update(controller, channel string, change func(*powerctl.State)) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	key := channelKey{controller, channel}
	state := r.states[key]
	change(&state)
	r.states[key] = state
}

func (r *Recorder) state(controller, channel string) powerctl.State {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.states[channelKey{controller, channel}]
}

// Driver is the fake driver; its type name is "fake" unless overridden.
type Driver struct {
	recorder    *Recorder
	typeName    string
	nativeCycle bool
	batching    bool
	checking    bool
}

type DriverOption func(*Driver)

// WithNativeCycle makes endpoints implement powerctl.Cycler.
func WithNativeCycle() DriverOption { return func(d *Driver) { d.nativeCycle = true } }

// WithBatching makes controllers implement powerctl.PowerBatcher.
func WithBatching() DriverOption { return func(d *Driver) { d.batching = true } }

// WithChecker makes controllers implement powerctl.Checker.
func WithChecker() DriverOption { return func(d *Driver) { d.checking = true } }

func WithTypeName(name string) DriverOption { return func(d *Driver) { d.typeName = name } }

func NewDriver(recorder *Recorder, options ...DriverOption) *Driver {
	driver := &Driver{recorder: recorder, typeName: defaultTypeName}
	for _, option := range options {
		option(driver)
	}
	return driver
}

func (d *Driver) Type() string { return d.typeName }

func (d *Driver) ValidateController(spec config.ControllerSpec) error {
	for _, name := range spec.Capabilities {
		if _, err := powerctl.ParseCapabilityName(name); err != nil {
			return fmt.Errorf("controller %q: %w", spec.Name, err)
		}
	}
	return nil
}

func (d *Driver) NormalizeChannel(_ config.ControllerSpec, channel string) (string, error) {
	if channel == "" {
		return "0", nil
	}
	return channel, nil
}

// Capabilities panics on an unparseable name because ValidateController runs first.
func (d *Driver) Capabilities(spec config.ControllerSpec, _ string) powerctl.CapabilitySet {
	set := powerctl.NewCapabilitySet(powerctl.CapCycle)
	if len(spec.Capabilities) == 0 {
		return set | powerctl.NewCapabilitySet(powerctl.CapPower)
	}
	for _, name := range spec.Capabilities {
		capability, err := powerctl.ParseCapabilityName(name)
		if err != nil {
			panic(err)
		}
		set |= powerctl.NewCapabilitySet(capability)
	}
	return set
}

func (d *Driver) Open(spec config.ControllerSpec, env powerctl.DriverEnv) (powerctl.Controller, error) {
	d.recorder.recordOpen(spec.Name, env)
	base := fakeController{driver: d, name: spec.Name, credentials: env.Credentials}
	switch {
	case d.batching && d.checking:
		return &batchingCheckingController{batchingController{base}}, nil
	case d.batching:
		return &batchingController{base}, nil
	case d.checking:
		return &checkingController{base}, nil
	}
	return &base, nil
}

type fakeController struct {
	driver      *Driver
	name        string
	credentials credentials.Credentials
}

// checkCredentials resolves lazily, like a real driver, so only the controller
// that needs an unset variable fails.
func (c *fakeController) checkCredentials() error {
	if _, _, err := c.credentials.Username(); err != nil {
		return err
	}
	_, _, err := c.credentials.Password()
	return err
}

func (c *fakeController) Endpoint(channel string) (powerctl.Endpoint, error) {
	endpoint := &fakeEndpoint{controller: c, channel: channel}
	if c.driver.nativeCycle {
		return &cyclingEndpoint{endpoint}, nil
	}
	return endpoint, nil
}

type batchingController struct{ fakeController }

func (c *batchingController) SetPowerMany(ctx context.Context, channels []string, on bool) map[string]error {
	results := make(map[string]error, len(channels))
	if err := c.checkCredentials(); err != nil {
		for _, channel := range channels {
			results[channel] = err
		}
		return results
	}
	recorder := c.driver.recorder
	end := recorder.begin(Call{Controller: c.name, Method: "SetPowerMany", Args: []any{append([]string(nil), channels...), on}})
	defer end()
	for _, channel := range channels {
		err := recorder.outcome(ctx, c.name, channel)
		if err == nil {
			recorder.update(c.name, channel, func(state *powerctl.State) { state.On = on })
		}
		results[channel] = err
	}
	return results
}

type checkingController struct{ fakeController }

func (c *checkingController) Check(ctx context.Context, channels []string) error {
	return c.check(ctx, channels)
}

type batchingCheckingController struct{ batchingController }

func (c *batchingCheckingController) Check(ctx context.Context, channels []string) error {
	return c.check(ctx, channels)
}

// check records one Check call, then fails with the first configured channel failure.
func (c *fakeController) check(ctx context.Context, channels []string) error {
	if err := c.checkCredentials(); err != nil {
		return err
	}
	recorder := c.driver.recorder
	end := recorder.begin(Call{Controller: c.name, Method: "Check", Args: []any{append([]string(nil), channels...)}})
	defer end()
	for _, channel := range channels {
		if err := recorder.outcome(ctx, c.name, channel); err != nil {
			return fmt.Errorf("channel %s: %w", channel, err)
		}
	}
	return nil
}

type fakeEndpoint struct {
	controller *fakeController
	channel    string
}

// run is the common path: credentials, record, block or fail, then apply.
func (e *fakeEndpoint) run(ctx context.Context, method string, args []any, apply func(*powerctl.State)) error {
	if err := e.controller.checkCredentials(); err != nil {
		return err
	}
	recorder := e.controller.driver.recorder
	end := recorder.begin(Call{Controller: e.controller.name, Channel: e.channel, Method: method, Args: args})
	defer end()
	if err := recorder.outcome(ctx, e.controller.name, e.channel); err != nil {
		return err
	}
	if apply != nil {
		recorder.update(e.controller.name, e.channel, apply)
	}
	return nil
}

func (e *fakeEndpoint) SetPower(ctx context.Context, on bool) error {
	return e.run(ctx, "SetPower", []any{on}, func(state *powerctl.State) { state.On = on })
}

func (e *fakeEndpoint) State(ctx context.Context) (powerctl.State, error) {
	if err := e.run(ctx, "State", nil, nil); err != nil {
		return powerctl.State{}, err
	}
	return e.controller.driver.recorder.state(e.controller.name, e.channel), nil
}

func (e *fakeEndpoint) SetBrightness(ctx context.Context, percent int) error {
	return e.run(ctx, "SetBrightness", []any{percent}, func(state *powerctl.State) {
		state.On = true
		state.Brightness = &percent
	})
}

func (e *fakeEndpoint) SetColor(ctx context.Context, color powerctl.RGB) error {
	return e.run(ctx, "SetColor", []any{color}, func(state *powerctl.State) {
		state.On = true
		state.Color = &color
		state.Kelvin = nil
	})
}

func (e *fakeEndpoint) SetColorTemperature(ctx context.Context, kelvin int) error {
	return e.run(ctx, "SetColorTemperature", []any{kelvin}, func(state *powerctl.State) {
		state.On = true
		state.Kelvin = &kelvin
		state.Color = nil
	})
}

// cyclingEndpoint adds powerctl.Cycler so a type assertion succeeds only when
// WithNativeCycle was requested.
type cyclingEndpoint struct{ *fakeEndpoint }

func (e *cyclingEndpoint) Cycle(ctx context.Context, offFor time.Duration) error {
	return e.run(ctx, "Cycle", []any{offFor}, nil)
}

// Clock records requested sleeps and returns immediately. The zero value is ready to use.
type Clock struct {
	mutex  sync.Mutex
	sleeps []time.Duration
}

func (c *Clock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.sleeps = append(c.sleeps, d)
	return nil
}

func (c *Clock) Sleeps() []time.Duration {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return append([]time.Duration(nil), c.sleeps...)
}
