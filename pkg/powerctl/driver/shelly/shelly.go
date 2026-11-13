// Package shelly drives Shelly relays and plugs over their local HTTP API.
// Gen1 devices use the /relay REST API with basic auth; Gen2+ devices use the
// /rpc API with digest auth. The generation is detected on first use.
package shelly

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
)

const (
	TypeName = "shelly"

	generationAuto = "auto"
	generationOne  = 1
	generationTwo  = 2

	// maxResponseBytes bounds how much of a device response is read; the real
	// payloads are well under a kilobyte.
	maxResponseBytes = 1 << 20
)

// Driver is the powerctl.Driver for Shelly devices.
type Driver struct{}

func (Driver) Type() string { return TypeName }

func (Driver) ValidateController(spec config.ControllerSpec) error {
	if spec.Address == "" {
		return fmt.Errorf("controller %q: shelly requires an address", spec.Name)
	}
	switch spec.Generation {
	case "", generationAuto, "1", "2":
	default:
		return fmt.Errorf("controller %q: generation %q is not one of auto, 1, 2", spec.Name, spec.Generation)
	}
	if len(spec.Capabilities) > 0 {
		return fmt.Errorf("controller %q: shelly does not take capabilities; they are fixed to power and cycle", spec.Name)
	}
	if spec.URLScheme != "" {
		return fmt.Errorf("controller %q: url_scheme does not apply to shelly", spec.Name)
	}
	return nil
}

func (Driver) NormalizeChannel(spec config.ControllerSpec, channel string) (string, error) {
	identifier, err := parseChannel(channel)
	if err != nil {
		return "", fmt.Errorf("controller %q: %w", spec.Name, err)
	}
	return strconv.Itoa(identifier), nil
}

func (Driver) Capabilities(config.ControllerSpec, string) powerctl.CapabilitySet {
	return powerctl.NewCapabilitySet(powerctl.CapPower, powerctl.CapCycle)
}

func (Driver) Open(spec config.ControllerSpec, driverEnv powerctl.DriverEnv) (powerctl.Controller, error) {
	options := []Option{WithCredentials(driverEnv.Credentials)}
	if driverEnv.HTTPClient != nil {
		options = append(options, WithHTTPClient(driverEnv.HTTPClient))
	}
	switch spec.Generation {
	case "1":
		options = append(options, WithGeneration(generationOne))
	case "2":
		options = append(options, WithGeneration(generationTwo))
	}
	return New(spec.Address, options...), nil
}

// parseChannel accepts a relay index. The empty channel means the first relay.
func parseChannel(channel string) (int, error) {
	if channel == "" {
		return 0, nil
	}
	identifier, err := strconv.ParseUint(channel, 10, 31)
	if err != nil {
		return 0, fmt.Errorf("shelly channel %q must be a non-negative relay number", channel)
	}
	return int(identifier), nil
}

// Controller is one Shelly device. It is safe for concurrent use.
type Controller struct {
	address     string
	credentials credentials.Credentials
	httpClient  *http.Client

	// pinned is 0 for auto-detection.
	pinned int

	mutex    sync.Mutex
	detected int
}

type Option func(*Controller)

func WithCredentials(deviceCredentials credentials.Credentials) Option {
	return func(c *Controller) { c.credentials = deviceCredentials }
}

func WithHTTPClient(client *http.Client) Option {
	return func(c *Controller) { c.httpClient = client }
}

// WithGeneration pins the device generation (1 or 2) and skips detection.
func WithGeneration(generation int) Option {
	if generation != generationOne && generation != generationTwo {
		panic(fmt.Sprintf("shelly: generation must be 1 or 2, got %d", generation))
	}
	return func(c *Controller) { c.pinned = generation }
}

// New does no network I/O. Without WithCredentials the device is addressed
// without authentication.
func New(address string, options ...Option) *Controller {
	if address == "" {
		panic("shelly: address must not be empty")
	}
	controller := &Controller{
		address:     address,
		credentials: credentials.New("", "", func(string) (string, bool) { return "", false }),
		httpClient:  http.DefaultClient,
	}
	for _, option := range options {
		option(controller)
	}
	return controller
}

func (c *Controller) Endpoint(channel string) (powerctl.Endpoint, error) {
	identifier, err := parseChannel(channel)
	if err != nil {
		return nil, err
	}
	return &endpoint{controller: c, channel: identifier}, nil
}

// protocol is the per-generation wire format.
type protocol interface {
	setPower(ctx context.Context, channel int, on bool) error
	state(ctx context.Context, channel int) (powerctl.State, error)
	cycle(ctx context.Context, channel int, offFor time.Duration) error
}

func (c *Controller) protocol(ctx context.Context) (protocol, error) {
	generation, err := c.generation(ctx)
	if err != nil {
		return nil, err
	}
	if generation == generationOne {
		return gen1{c}, nil
	}
	return gen2{c}, nil
}

// generation holds the mutex across detection so concurrent first calls make
// one /shelly request. A failure is not cached, so the next call retries.
func (c *Controller) generation(ctx context.Context) (int, error) {
	if c.pinned != 0 {
		return c.pinned, nil
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.detected != 0 {
		return c.detected, nil
	}
	var identity struct {
		Generation *int   `json:"gen"`
		Type       string `json:"type"`
	}
	// Detection answers a digest challenge when a password is configured, since
	// a Gen2+ device with auth enabled may also protect /shelly; the transport
	// only reacts to a 401, so an open Gen1 /shelly is unaffected.
	client, err := gen2{c}.client()
	if err != nil {
		return 0, fmt.Errorf("detect generation: %w", err)
	}
	if err := c.getJSON(ctx, client, "/shelly", "", nil, &identity); err != nil {
		return 0, fmt.Errorf("detect generation: %w", err)
	}
	switch {
	case identity.Generation != nil && *identity.Generation >= generationTwo:
		c.detected = generationTwo
	case identity.Generation == nil && identity.Type != "":
		c.detected = generationOne
	default:
		return 0, fmt.Errorf("detect generation: %s /shelly response is neither Gen1 (type) nor Gen2+ (gen >= 2)", c.address)
	}
	return c.detected, nil
}

// statusError carries the HTTP status so callers can treat specific codes,
// such as a missing meter, as data rather than failure.
type statusError struct {
	address string
	path    string
	code    int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("shelly %s: %s returned HTTP %d", e.address, e.path, e.code)
}

// getJSON issues a GET and decodes the JSON body into target. These devices
// only offer plain HTTP on the LAN, so the scheme is always http.
func (c *Controller) getJSON(ctx context.Context, client *http.Client, path, rawQuery string, prepare func(*http.Request), target any) error {
	deviceURL := url.URL{Scheme: "http", Host: c.address, Path: path, RawQuery: rawQuery}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, deviceURL.String(), nil)
	if err != nil {
		return fmt.Errorf("shelly %s: %w", c.address, err)
	}
	if prepare != nil {
		prepare(request)
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("shelly %s: %w", c.address, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return &statusError{address: c.address, path: path, code: response.StatusCode}
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxResponseBytes)).Decode(target); err != nil {
		return fmt.Errorf("shelly %s: decode %s response: %w", c.address, path, err)
	}
	return nil
}

// timerSeconds rounds up so the device is never off for less than asked.
func timerSeconds(offFor time.Duration) int {
	if offFor == 0 {
		offFor = powerctl.DefaultCycleOffTime
	}
	return int((offFor + time.Second - 1) / time.Second)
}

type endpoint struct {
	controller *Controller
	channel    int
}

func (e *endpoint) SetPower(ctx context.Context, on bool) error {
	wire, err := e.controller.protocol(ctx)
	if err != nil {
		return err
	}
	return wire.setPower(ctx, e.channel, on)
}

func (e *endpoint) State(ctx context.Context) (powerctl.State, error) {
	wire, err := e.controller.protocol(ctx)
	if err != nil {
		return powerctl.State{}, err
	}
	return wire.state(ctx, e.channel)
}

func (e *endpoint) Cycle(ctx context.Context, offFor time.Duration) error {
	wire, err := e.controller.protocol(ctx)
	if err != nil {
		return err
	}
	return wire.cycle(ctx, e.channel, offFor)
}
