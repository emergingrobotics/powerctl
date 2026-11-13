package powerctl

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
)

// Capability is one bit flag describing what an endpoint can do.
type Capability uint8

const (
	CapPower Capability = 1 << iota
	CapCycle
	CapBrightness
	CapColor
	CapColorTemp
)

// capabilityNames is ordered to define the order Names reports.
var capabilityNames = []struct {
	capability Capability
	name       string
}{
	{CapPower, "power"},
	{CapCycle, "cycle"},
	{CapBrightness, "brightness"},
	{CapColor, "color"},
	{CapColorTemp, "ct"},
}

// CapabilitySet is a bit set of Capability values.
type CapabilitySet uint8

func NewCapabilitySet(capabilities ...Capability) CapabilitySet {
	var set CapabilitySet
	for _, capability := range capabilities {
		set |= CapabilitySet(capability)
	}
	return set
}

func (s CapabilitySet) Has(capability Capability) bool {
	return s&CapabilitySet(capability) != 0
}

// Names returns the member names in the order power, cycle, brightness, color, ct.
func (s CapabilitySet) Names() []string {
	names := []string{}
	for _, entry := range capabilityNames {
		if s.Has(entry.capability) {
			names = append(names, entry.name)
		}
	}
	return names
}

// ParseCapabilityName accepts the names allowed in config. Cycle is excluded
// because it is implied for every switchable endpoint rather than declared.
func ParseCapabilityName(name string) (Capability, error) {
	switch strings.ToLower(name) {
	case "power":
		return CapPower, nil
	case "brightness":
		return CapBrightness, nil
	case "color":
		return CapColor, nil
	case "ct":
		return CapColorTemp, nil
	}
	return 0, fmt.Errorf("unknown capability %q (want power, brightness, color or ct)", name)
}

type Switcher interface {
	SetPower(ctx context.Context, on bool) error
	State(ctx context.Context) (State, error)
}

// Cycler power-cycles natively. offFor of 0 means device-native timing.
type Cycler interface {
	Cycle(ctx context.Context, offFor time.Duration) error
}

// Dimmer sets brightness and also turns the light on.
type Dimmer interface {
	SetBrightness(ctx context.Context, percent int) error
}

// Colorer sets an RGB color and also turns the light on.
type Colorer interface {
	SetColor(ctx context.Context, color RGB) error
}

// ColorTemperer sets a color temperature and also turns the light on.
type ColorTemperer interface {
	SetColorTemperature(ctx context.Context, kelvin int) error
}

type Endpoint interface {
	Switcher
}

type Controller interface {
	Endpoint(channel string) (Endpoint, error)
}

// PowerBatcher is optional on a Controller; it lets one device call switch
// several channels. The result maps each requested channel to its error.
type PowerBatcher interface {
	SetPowerMany(ctx context.Context, channels []string, on bool) map[string]error
}

// Clock exists so cycle timing can be tested without real sleeps.
type Clock interface {
	Sleep(ctx context.Context, d time.Duration) error
}

type RealClock struct{}

func (RealClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// DriverEnv carries everything a driver may need that is not in the controller spec.
type DriverEnv struct {
	Credentials credentials.Credentials
	HTTPClient  *http.Client
	Logger      *slog.Logger
	Clock       Clock
	Transition  time.Duration
	CacheDir    string
	// Timeout is the Manager's per-operation timeout, for drivers whose
	// client library does network I/O outside any context, such as at
	// construction.
	Timeout time.Duration
}

type Driver interface {
	Type() string
	ValidateController(spec config.ControllerSpec) error
	NormalizeChannel(spec config.ControllerSpec, channel string) (string, error)
	Capabilities(spec config.ControllerSpec, channel string) CapabilitySet
	// Open must not do network I/O; credentials resolve lazily on first use.
	Open(spec config.ControllerSpec, env DriverEnv) (Controller, error)
}
