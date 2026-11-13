package tasmota

import (
	"context"
	"fmt"
	"strconv"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
)

const (
	// MinMireds and MaxMireds are the CT range Tasmota accepts.
	MinMireds = 153
	MaxMireds = 500

	// colorHexDigits is the RGB prefix of Color; longer values append white channels.
	colorHexDigits = 6
	hexBase        = 16
	bitsPerByte    = 8
)

// lightCapabilities are the capabilities that make a device a bulb.
var lightCapabilities = powerctl.NewCapabilitySet(powerctl.CapBrightness, powerctl.CapColor, powerctl.CapColorTemp)

// requireCapability enforces the Manager's contract that it checks capabilities first.
func (e *endpoint) requireCapability(capability powerctl.Capability, name string) {
	if !e.controller.capabilities.Has(capability) {
		panic(fmt.Sprintf("tasmota %s: %s used without the capability being declared", e.controller.address, name))
	}
}

func (e *endpoint) SetBrightness(ctx context.Context, percent int) error {
	e.requireCapability(powerctl.CapBrightness, "SetBrightness")
	return e.setLight(ctx, fmt.Sprintf("Dimmer %d", percent), "Dimmer")
}

func (e *endpoint) SetColor(ctx context.Context, color powerctl.RGB) error {
	e.requireCapability(powerctl.CapColor, "SetColor")
	return e.setLight(ctx, fmt.Sprintf("Color %02X%02X%02X", color.R, color.G, color.B), "Color")
}

func (e *endpoint) SetColorTemperature(ctx context.Context, kelvin int) error {
	e.requireCapability(powerctl.CapColorTemp, "SetColorTemperature")
	mireds := min(max(powerctl.KelvinToMireds(kelvin), MinMireds), MaxMireds)
	return e.setLight(ctx, fmt.Sprintf("CT %d", mireds), "CT")
}

// setLight runs a light command and requires the device to echo echoKey.
// Tasmota answers 200 even to a command it does not know ({"Command":"Unknown"})
// or refuses ({"WARNING":...}), so the echo is the only proof it took effect.
func (e *endpoint) setLight(ctx context.Context, cmnd, echoKey string) error {
	response, err := e.controller.command(ctx, cmnd)
	if err != nil {
		return err
	}
	if _, found := response[echoKey]; !found {
		return fmt.Errorf("tasmota %s: %q response lacks %s: %v", e.controller.address, cmnd, echoKey, response)
	}
	return nil
}

// bulbState reads the single State command, which reports power, dimmer,
// color and CT together. Only declared capabilities are read back.
func (e *endpoint) bulbState(ctx context.Context) (powerctl.State, error) {
	const cmnd = "State"
	response, err := e.controller.command(ctx, cmnd)
	if err != nil {
		return powerctl.State{}, err
	}
	on, err := e.powerFrom(response, cmnd)
	if err != nil {
		return powerctl.State{}, err
	}
	state := powerctl.State{On: on}
	capabilities := e.controller.capabilities
	if raw, found := response["Dimmer"]; found && capabilities.Has(powerctl.CapBrightness) {
		percent, isNumber := raw.(float64)
		if !isNumber {
			return powerctl.State{}, fmt.Errorf("tasmota %s: %q Dimmer is %v, want a number", e.controller.address, cmnd, raw)
		}
		brightness := int(percent)
		state.Brightness = &brightness
	}
	if raw, found := response["Color"]; found && capabilities.Has(powerctl.CapColor) {
		color, err := e.parseColor(raw, cmnd)
		if err != nil {
			return powerctl.State{}, err
		}
		state.Color = &color
	}
	if raw, found := response["CT"]; found && capabilities.Has(powerctl.CapColorTemp) {
		mireds, isNumber := raw.(float64)
		if !isNumber || mireds < 1 {
			return powerctl.State{}, fmt.Errorf("tasmota %s: %q CT is %v, want a positive number", e.controller.address, cmnd, raw)
		}
		kelvin := powerctl.MiredsToKelvin(int(mireds))
		state.Kelvin = &kelvin
	}
	return state, nil
}

func (e *endpoint) parseColor(raw any, cmnd string) (powerctl.RGB, error) {
	text, isText := raw.(string)
	if !isText || len(text) < colorHexDigits {
		return powerctl.RGB{}, fmt.Errorf("tasmota %s: %q Color is %v, want at least %d hex digits", e.controller.address, cmnd, raw, colorHexDigits)
	}
	value, err := strconv.ParseUint(text[:colorHexDigits], hexBase, 32)
	if err != nil {
		return powerctl.RGB{}, fmt.Errorf("tasmota %s: %q Color %q is not hex: %w", e.controller.address, cmnd, text, err)
	}
	return powerctl.RGB{R: uint8(value >> (2 * bitsPerByte)), G: uint8(value >> bitsPerByte), B: uint8(value)}, nil
}
