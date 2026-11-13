// Package kauf drives KAUF bulbs running ESPHome through the web_server
// component's REST API (/light/<entity>/...).
package kauf

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
)

const (
	TypeName = "kauf"

	schemeObjectID = "object_id"
	schemeName     = "name"

	maxRawBrightness = 255
	maxPercent       = 100
)

// fixedCapabilities are not configurable: every KAUF bulb is a full-color
// tunable-white light.
var fixedCapabilities = powerctl.NewCapabilitySet(
	powerctl.CapPower, powerctl.CapCycle, powerctl.CapBrightness, powerctl.CapColor, powerctl.CapColorTemp)

// rgbModes are the ESPHome color_mode values in which the bulb shows the color
// object; whiteModes those in which it shows a color temperature. Stock KAUF
// firmware is rgbww, so white mode reports cold_warm_white, not color_temp.
var (
	rgbModes = map[string]bool{
		"rgb": true, "rgb_white": true, "rgbw": true, "rgb_cold_warm_white": true, "rgbww": true,
	}
	whiteModes = map[string]bool{
		"color_temp": true, "color_temperature": true, "cold_warm_white": true, "cwww": true,
		"rgb_color_temperature": true, "rgbct": true,
	}
)

// Driver is the powerctl.Driver for KAUF (ESPHome) bulbs.
type Driver struct{}

func (Driver) Type() string { return TypeName }

func (Driver) ValidateController(spec config.ControllerSpec) error {
	if spec.Address == "" {
		return fmt.Errorf("controller %q: kauf requires an address", spec.Name)
	}
	if spec.Generation != "" {
		return fmt.Errorf("controller %q: generation does not apply to kauf", spec.Name)
	}
	if len(spec.Capabilities) > 0 {
		return fmt.Errorf("controller %q: kauf does not take capabilities; they are fixed to power, cycle, brightness, color and ct", spec.Name)
	}
	switch spec.URLScheme {
	case "", schemeObjectID, schemeName:
		return nil
	}
	return fmt.Errorf("controller %q: url_scheme %q is not one of %s, %s", spec.Name, spec.URLScheme, schemeObjectID, schemeName)
}

// NormalizeChannel keeps an empty channel empty: the light entity is then
// discovered from the bulb. Discovery yields an object id, so the name scheme
// needs the entity name spelled out.
func (Driver) NormalizeChannel(spec config.ControllerSpec, channel string) (string, error) {
	if channel == "" && spec.URLScheme == schemeName {
		return "", fmt.Errorf("controller %q: url_scheme name requires channel to hold the entity name", spec.Name)
	}
	return channel, nil
}

func (Driver) Capabilities(config.ControllerSpec, string) powerctl.CapabilitySet {
	return fixedCapabilities
}

func (Driver) Open(spec config.ControllerSpec, driverEnv powerctl.DriverEnv) (powerctl.Controller, error) {
	options := []Option{
		WithCredentials(driverEnv.Credentials),
		WithTransition(driverEnv.Transition),
		WithURLScheme(spec.URLScheme),
	}
	if driverEnv.HTTPClient != nil {
		options = append(options, WithHTTPClient(driverEnv.HTTPClient))
	}
	return New(spec.Address, options...), nil
}

// Controller is one KAUF bulb. It is safe for concurrent use.
type Controller struct {
	address     string
	credentials credentials.Credentials
	httpClient  *http.Client
	urlScheme   string
	transition  time.Duration

	// mutex guards discovered, the entity found through /events when no
	// channel is configured.
	mutex      sync.Mutex
	discovered string
}

type Option func(*Controller)

func WithCredentials(deviceCredentials credentials.Credentials) Option {
	return func(c *Controller) { c.credentials = deviceCredentials }
}

func WithHTTPClient(client *http.Client) Option {
	return func(c *Controller) { c.httpClient = client }
}

// WithURLScheme selects object_id (the default, also for "") or name.
func WithURLScheme(scheme string) Option {
	switch scheme {
	case "", schemeObjectID, schemeName:
	default:
		panic(fmt.Sprintf("kauf: url scheme %q is not %s or %s", scheme, schemeObjectID, schemeName))
	}
	return func(c *Controller) {
		if scheme == "" {
			scheme = schemeObjectID
		}
		c.urlScheme = scheme
	}
}

// WithTransition makes every turn_on fade over d; zero omits the parameter.
func WithTransition(transition time.Duration) Option {
	if transition < 0 {
		panic(fmt.Sprintf("kauf: transition must not be negative, got %s", transition))
	}
	return func(c *Controller) { c.transition = transition }
}

// New does no network I/O. Without WithCredentials the device is addressed
// without authentication.
func New(address string, options ...Option) *Controller {
	if address == "" {
		panic("kauf: address must not be empty")
	}
	controller := &Controller{
		address:     address,
		credentials: credentials.New("", "", func(string) (string, bool) { return "", false }),
		httpClient:  http.DefaultClient,
		urlScheme:   schemeObjectID,
	}
	for _, option := range options {
		option(controller)
	}
	return controller
}

func (c *Controller) Endpoint(channel string) (powerctl.Endpoint, error) {
	return &endpoint{controller: c, entity: channel}, nil
}

// authorize resolves credentials lazily so a missing variable only fails this
// device. Basic auth is only used when a password is configured.
func (c *Controller) authorize(request *http.Request) error {
	password, passwordConfigured, err := c.credentials.Password()
	if err != nil {
		return fmt.Errorf("kauf %s: %w", c.address, err)
	}
	username, usernameConfigured, err := c.credentials.Username()
	if err != nil {
		return fmt.Errorf("kauf %s: %w", c.address, err)
	}
	switch {
	case !passwordConfigured && usernameConfigured:
		return fmt.Errorf("kauf %s: web auth needs password_env as well as username_env", c.address)
	case !passwordConfigured:
		return nil
	case !usernameConfigured:
		return fmt.Errorf("kauf %s: web auth with password_env needs username_env", c.address)
	}
	request.SetBasicAuth(username, password)
	return nil
}

// send issues one request against a light entity; an empty entity is
// discovered first. ESPHome serves plain HTTP on
// the LAN, so the scheme is always http. A nil target ignores the body.
func (c *Controller) send(ctx context.Context, method, entity, action, rawQuery string, target any) error {
	entity, err := c.resolveEntity(ctx, entity)
	if err != nil {
		return err
	}
	escapedEntity := url.PathEscape(entity)
	path, escapedPath := "/light/"+entity, "/light/"+escapedEntity
	if action != "" {
		path += "/" + action
		escapedPath += "/" + action
	}
	deviceURL := url.URL{Scheme: "http", Host: httpx.URLHost(c.address), Path: path, RawPath: escapedPath, RawQuery: rawQuery}
	request, err := http.NewRequestWithContext(ctx, method, deviceURL.String(), nil)
	if err != nil {
		return fmt.Errorf("kauf %s: %w", c.address, err)
	}
	if err := c.authorize(request); err != nil {
		return err
	}
	return httpx.Call{
		Client:  c.httpClient,
		Request: request,
		Owner:   "kauf " + c.address,
		Subject: escapedPath,
		Target:  target,
	}.Do()
}

type endpoint struct {
	controller *Controller
	entity     string
}

// turnOn sends turn_on with the given parameters plus the configured
// transition. Parameters keep the order given so requests read predictably.
func (e *endpoint) turnOn(ctx context.Context, parameters ...[2]string) error {
	if e.controller.transition > 0 {
		seconds := strconv.FormatFloat(e.controller.transition.Seconds(), 'f', -1, 64)
		parameters = append(parameters, [2]string{"transition", seconds})
	}
	pairs := make([]string, 0, len(parameters))
	for _, parameter := range parameters {
		pairs = append(pairs, url.QueryEscape(parameter[0])+"="+url.QueryEscape(parameter[1]))
	}
	return e.controller.send(ctx, http.MethodPost, e.entity, "turn_on", strings.Join(pairs, "&"), nil)
}

func (e *endpoint) SetPower(ctx context.Context, on bool) error {
	if on {
		return e.turnOn(ctx)
	}
	return e.controller.send(ctx, http.MethodPost, e.entity, "turn_off", "", nil)
}

func (e *endpoint) SetBrightness(ctx context.Context, percent int) error {
	raw := int(math.Round(float64(percent) * maxRawBrightness / maxPercent))
	return e.turnOn(ctx, [2]string{"brightness", strconv.Itoa(raw)})
}

func (e *endpoint) SetColor(ctx context.Context, color powerctl.RGB) error {
	return e.turnOn(ctx,
		[2]string{"r", strconv.Itoa(int(color.R))},
		[2]string{"g", strconv.Itoa(int(color.G))},
		[2]string{"b", strconv.Itoa(int(color.B))})
}

func (e *endpoint) SetColorTemperature(ctx context.Context, kelvin int) error {
	return e.turnOn(ctx, [2]string{"color_temp", strconv.Itoa(powerctl.KelvinToMireds(kelvin))})
}

// lightState is the subset of the ESPHome light JSON the driver reads.
type lightState struct {
	State      string   `json:"state"`
	Brightness *float64 `json:"brightness"`
	ColorMode  string   `json:"color_mode"`
	Color      *struct {
		R uint8 `json:"r"`
		G uint8 `json:"g"`
		B uint8 `json:"b"`
	} `json:"color"`
	ColorTemp *float64 `json:"color_temp"`
}

func (e *endpoint) State(ctx context.Context) (powerctl.State, error) {
	var reported lightState
	if err := e.controller.send(ctx, http.MethodGet, e.entity, "", "", &reported); err != nil {
		return powerctl.State{}, err
	}
	entity, err := e.controller.resolveEntity(ctx, e.entity)
	if err != nil {
		return powerctl.State{}, err
	}
	state := powerctl.State{}
	switch {
	case strings.EqualFold(reported.State, "ON"):
		state.On = true
	case strings.EqualFold(reported.State, "OFF"):
	default:
		return powerctl.State{}, fmt.Errorf("kauf %s: light %q reports state %q, want ON or OFF", e.controller.address, entity, reported.State)
	}
	if reported.Brightness != nil {
		percent := int(math.Round(*reported.Brightness * maxPercent / maxRawBrightness))
		state.Brightness = &percent
	}
	// Only the active color mode is meaningful; ESPHome may keep reporting the
	// last value of the other one. Unknown modes report neither.
	switch {
	case rgbModes[reported.ColorMode] && reported.Color != nil:
		color := powerctl.RGB{R: reported.Color.R, G: reported.Color.G, B: reported.Color.B}
		state.Color = &color
	case whiteModes[reported.ColorMode] && reported.ColorTemp != nil && *reported.ColorTemp >= 1:
		kelvin := powerctl.MiredsToKelvin(int(math.Round(*reported.ColorTemp)))
		state.Kelvin = &kelvin
	}
	return state, nil
}

// Check requires every configured light entity to answer a GET with 200.
func (c *Controller) Check(ctx context.Context, channels []string) error {
	for _, channel := range channels {
		entity, err := c.resolveEntity(ctx, channel)
		if err != nil {
			return err
		}
		if err := c.send(ctx, http.MethodGet, entity, "", "", nil); err != nil {
			return fmt.Errorf("entity %q: %w", entity, err)
		}
	}
	return nil
}
