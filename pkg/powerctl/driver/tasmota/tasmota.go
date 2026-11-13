// Package tasmota drives Tasmota relays and plugs over the local HTTP command
// interface (/cm). Bulb features live in light.go and use the same command helper.
package tasmota

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
)

const (
	TypeName = "tasmota"

	// defaultUsername is Tasmota's fixed web admin user; only the password is
	// configurable on the device unless the config names another user.
	defaultUsername = "admin"

	firstChannel = 1
)

// Driver is the powerctl.Driver for Tasmota devices.
type Driver struct{}

func (Driver) Type() string { return TypeName }

func (Driver) ValidateController(spec config.ControllerSpec) error {
	if spec.Address == "" {
		return fmt.Errorf("controller %q: tasmota requires an address", spec.Name)
	}
	if spec.Generation != "" {
		return fmt.Errorf("controller %q: generation does not apply to tasmota", spec.Name)
	}
	if spec.URLScheme != "" {
		return fmt.Errorf("controller %q: url_scheme does not apply to tasmota", spec.Name)
	}
	_, err := declaredCapabilities(spec)
	return err
}

func (Driver) NormalizeChannel(spec config.ControllerSpec, channel string) (string, error) {
	identifier, err := parseChannel(channel)
	if err != nil {
		return "", fmt.Errorf("controller %q: %w", spec.Name, err)
	}
	declared, err := declaredCapabilities(spec)
	if err != nil {
		return "", err
	}
	if declared&lightCapabilities != 0 && identifier != firstChannel {
		return "", fmt.Errorf("controller %q: a tasmota bulb has a single channel, got channel %d", spec.Name, identifier)
	}
	return strconv.Itoa(identifier), nil
}

// Capabilities assumes ValidateController already accepted the spec.
func (Driver) Capabilities(spec config.ControllerSpec, _ string) powerctl.CapabilitySet {
	declared, err := declaredCapabilities(spec)
	if err != nil {
		panic(fmt.Sprintf("tasmota: Capabilities called on an invalid spec: %v", err))
	}
	return declared
}

func (Driver) Open(spec config.ControllerSpec, driverEnv powerctl.DriverEnv) (powerctl.Controller, error) {
	declared, err := declaredCapabilities(spec)
	if err != nil {
		return nil, err
	}
	options := []Option{WithCredentials(driverEnv.Credentials), WithCapabilities(declared)}
	if driverEnv.HTTPClient != nil {
		options = append(options, WithHTTPClient(driverEnv.HTTPClient))
	}
	return New(spec.Address, options...), nil
}

// declaredCapabilities resolves the config list. Cycle is always reported
// because the Manager synthesizes it from power.
func declaredCapabilities(spec config.ControllerSpec) (powerctl.CapabilitySet, error) {
	if len(spec.Capabilities) == 0 {
		return powerctl.NewCapabilitySet(powerctl.CapPower, powerctl.CapCycle), nil
	}
	declared := powerctl.NewCapabilitySet(powerctl.CapCycle)
	for _, name := range spec.Capabilities {
		capability, err := powerctl.ParseCapabilityName(name)
		if err != nil {
			return 0, fmt.Errorf("controller %q: %w", spec.Name, err)
		}
		declared |= powerctl.NewCapabilitySet(capability)
	}
	if !declared.Has(powerctl.CapPower) {
		return 0, fmt.Errorf("controller %q: capabilities must include power", spec.Name)
	}
	return declared, nil
}

// parseChannel accepts a 1-based relay number. The empty channel means the first.
func parseChannel(channel string) (int, error) {
	if channel == "" {
		return firstChannel, nil
	}
	identifier, err := strconv.ParseUint(channel, 10, 31)
	if err != nil || identifier < firstChannel {
		return 0, fmt.Errorf("tasmota channel %q must be a positive relay number", channel)
	}
	return int(identifier), nil
}

// Controller is one Tasmota device. It is safe for concurrent use.
type Controller struct {
	address      string
	credentials  credentials.Credentials
	httpClient   *http.Client
	capabilities powerctl.CapabilitySet
}

type Option func(*Controller)

func WithCredentials(deviceCredentials credentials.Credentials) Option {
	return func(c *Controller) { c.credentials = deviceCredentials }
}

func WithHTTPClient(client *http.Client) Option {
	return func(c *Controller) { c.httpClient = client }
}

func WithCapabilities(capabilities powerctl.CapabilitySet) Option {
	return func(c *Controller) { c.capabilities = capabilities }
}

// New does no network I/O. Without WithCredentials the device is addressed
// without web authentication.
func New(address string, options ...Option) *Controller {
	if address == "" {
		panic("tasmota: address must not be empty")
	}
	controller := &Controller{
		address:      address,
		credentials:  credentials.New("", "", func(string) (string, bool) { return "", false }),
		httpClient:   http.DefaultClient,
		capabilities: powerctl.NewCapabilitySet(powerctl.CapPower, powerctl.CapCycle),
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

// authQuery resolves credentials lazily so a missing variable only fails this
// device. Web auth is optional, but a lone username is a config mistake.
func (c *Controller) authQuery() (url.Values, error) {
	password, passwordConfigured, err := c.credentials.Password()
	if err != nil {
		return nil, fmt.Errorf("tasmota %s: %w", c.address, err)
	}
	username, usernameConfigured, err := c.credentials.Username()
	if err != nil {
		return nil, fmt.Errorf("tasmota %s: %w", c.address, err)
	}
	switch {
	case !passwordConfigured && usernameConfigured:
		return nil, fmt.Errorf("tasmota %s: web auth needs password_env as well as username_env", c.address)
	case !passwordConfigured:
		return url.Values{}, nil
	case !usernameConfigured:
		username = defaultUsername
	}
	return url.Values{"user": {username}, "password": {password}}, nil
}

// withoutURL unwraps a *url.Error so the URL, and the password in its query
// string, never reach the message. A non-empty stage prefixes the cause.
func (c *Controller) withoutURL(stage string, err error) error {
	var transport *url.Error
	if errors.As(err, &transport) {
		if stage == "" {
			stage = transport.Op
		}
		return fmt.Errorf("tasmota %s: %s: %w", c.address, stage, transport.Err)
	}
	if stage != "" {
		return fmt.Errorf("tasmota %s: %s: %w", c.address, stage, err)
	}
	return fmt.Errorf("tasmota %s: %w", c.address, err)
}

// command runs one Tasmota console command and returns the decoded JSON
// object. The device only offers plain HTTP on the LAN, so the scheme is
// always http. Web auth rides in the query string, hence transport errors are
// unwrapped to keep the URL, and the password in it, out of messages.
func (c *Controller) command(ctx context.Context, cmnd string) (map[string]any, error) {
	query, err := c.authQuery()
	if err != nil {
		return nil, err
	}
	query.Set("cmnd", cmnd)
	deviceURL := url.URL{Scheme: "http", Host: httpx.URLHost(c.address), Path: "/cm", RawQuery: query.Encode()}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, deviceURL.String(), nil)
	if err != nil {
		return nil, c.withoutURL("build request", err)
	}
	var decoded map[string]any
	err = httpx.Call{
		Client:                 c.httpClient,
		Request:                request,
		Owner:                  "tasmota " + c.address,
		Subject:                "/cm",
		SanitizeTransportError: func(err error) error { return c.withoutURL("", err) },
		Target:                 &decoded,
	}.Do()
	if err != nil {
		return nil, err
	}
	return decoded, nil
}

type endpoint struct {
	controller *Controller
	channel    int
}

// powerKeys lists the response keys that carry this channel's state. A
// single-relay device answers with the bare POWER key; multi-relay devices
// number every key.
func (e *endpoint) powerKeys() []string {
	numbered := "POWER" + strconv.Itoa(e.channel)
	if e.channel == firstChannel {
		return []string{numbered, "POWER"}
	}
	return []string{numbered}
}

// powerFrom reads the channel's ON/OFF value out of a command response.
func (e *endpoint) powerFrom(response map[string]any, cmnd string) (bool, error) {
	for _, key := range e.powerKeys() {
		raw, found := response[key]
		if !found {
			continue
		}
		text, isText := raw.(string)
		switch {
		case isText && strings.EqualFold(text, "ON"):
			return true, nil
		case isText && strings.EqualFold(text, "OFF"):
			return false, nil
		}
		return false, fmt.Errorf("tasmota %s: %q response has %s=%v, want ON or OFF", e.controller.address, cmnd, key, raw)
	}
	return false, fmt.Errorf("tasmota %s: %q response has none of %v: %v", e.controller.address, cmnd, e.powerKeys(), response)
}

func (e *endpoint) SetPower(ctx context.Context, on bool) error {
	word := "Off"
	if on {
		word = "On"
	}
	cmnd := fmt.Sprintf("Power%d %s", e.channel, word)
	response, err := e.controller.command(ctx, cmnd)
	if err != nil {
		return err
	}
	reported, err := e.powerFrom(response, cmnd)
	if err != nil {
		return err
	}
	if reported != on {
		return fmt.Errorf("tasmota %s: channel %d reports power=%t after %q", e.controller.address, e.channel, reported, cmnd)
	}
	return nil
}

func (e *endpoint) State(ctx context.Context) (powerctl.State, error) {
	if e.controller.capabilities&lightCapabilities != 0 {
		return e.bulbState(ctx)
	}
	cmnd := fmt.Sprintf("Power%d", e.channel)
	response, err := e.controller.command(ctx, cmnd)
	if err != nil {
		return powerctl.State{}, err
	}
	on, err := e.powerFrom(response, cmnd)
	if err != nil {
		return powerctl.State{}, err
	}
	state := powerctl.State{On: on}
	state.PowerW, err = e.powerDraw(ctx)
	if err != nil {
		return powerctl.State{}, err
	}
	return state, nil
}

// powerDraw reads Status 8. Devices without an energy sensor have no ENERGY
// block, and a per-channel array shorter than the channel means that channel
// is unmetered; both are data, not failure.
func (e *endpoint) powerDraw(ctx context.Context) (*float64, error) {
	const cmnd = "Status 8"
	response, err := e.controller.command(ctx, cmnd)
	if err != nil {
		return nil, err
	}
	sensors, _ := response["StatusSNS"].(map[string]any)
	energy, hasEnergy := sensors["ENERGY"].(map[string]any)
	if !hasEnergy {
		return nil, nil
	}
	raw, hasPower := energy["Power"]
	if !hasPower {
		return nil, nil
	}
	if perChannel, isArray := raw.([]any); isArray {
		index := e.channel - firstChannel
		if index >= len(perChannel) {
			return nil, nil
		}
		raw = perChannel[index]
	}
	watts, isNumber := raw.(float64)
	if !isNumber {
		return nil, fmt.Errorf("tasmota %s: %q ENERGY.Power is %v, want a number", e.controller.address, cmnd, raw)
	}
	return &watts, nil
}

// Check asks each channel for its power state. A relay the device does not
// have answers without a POWER<channel> key.
func (c *Controller) Check(ctx context.Context, channels []string) error {
	for _, channel := range channels {
		identifier, err := parseChannel(channel)
		if err != nil {
			return err
		}
		probe := &endpoint{controller: c, channel: identifier}
		cmnd := fmt.Sprintf("Power%d", identifier)
		response, err := c.command(ctx, cmnd)
		if err == nil {
			_, err = probe.powerFrom(response, cmnd)
		}
		if err != nil {
			return fmt.Errorf("channel %d: %w", identifier, err)
		}
	}
	return nil
}
