package tasmota_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/tasmota"
)

var bulbCapabilities = powerctl.NewCapabilitySet(
	powerctl.CapPower, powerctl.CapBrightness, powerctl.CapColor, powerctl.CapColorTemp)

func bulbEndpoint(t *testing.T, responses map[string]string) (powerctl.Endpoint, *requestLog) {
	t.Helper()
	log := &requestLog{}
	server := fakeDevice(t, log, responses)
	controller := tasmota.New(addressOf(server), tasmota.WithCapabilities(bulbCapabilities))
	return endpointOf(t, controller, ""), log
}

func TestTasmotaLightValidation(t *testing.T) {
	driver := tasmota.Driver{}
	spec := config.ControllerSpec{Name: "lamp", Address: "x", Capabilities: []string{"power", "brightness", "color", "ct"}}
	if err := driver.ValidateController(spec); err != nil {
		t.Fatalf("ValidateController: %v", err)
	}
	set := driver.Capabilities(spec, "1")
	for _, capability := range []powerctl.Capability{powerctl.CapPower, powerctl.CapCycle, powerctl.CapBrightness, powerctl.CapColor, powerctl.CapColorTemp} {
		if !set.Has(capability) {
			t.Errorf("capabilities %v missing %v", set.Names(), capability)
		}
	}
	for _, subset := range [][]string{{"power", "ct"}, {"power", "color"}, {"power", "brightness"}} {
		spec.Capabilities = subset
		if err := driver.ValidateController(spec); err != nil {
			t.Errorf("%v rejected: %v", subset, err)
		}
	}
	for _, rejected := range [][]string{{"brightness", "color"}, {"power", "sparkle"}} {
		spec.Capabilities = rejected
		if err := driver.ValidateController(spec); err == nil {
			t.Errorf("%v accepted", rejected)
		}
	}

	spec.Capabilities = []string{"power", "brightness"}
	if _, err := driver.NormalizeChannel(spec, "2"); err == nil || !strings.Contains(err.Error(), `"lamp"`) {
		t.Errorf("light on channel 2 error = %v, want error naming the controller", err)
	}
	if channel, err := driver.NormalizeChannel(spec, "1"); err != nil || channel != "1" {
		t.Errorf("NormalizeChannel(1) = %q, %v", channel, err)
	}
	spec.Capabilities = []string{"power"}
	if channel, err := driver.NormalizeChannel(spec, "2"); err != nil || channel != "2" {
		t.Errorf("relay channel 2 = %q, %v", channel, err)
	}
}

func TestTasmotaLight(t *testing.T) {
	endpoint, log := bulbEndpoint(t, map[string]string{
		"Dimmer 30":    `{"POWER":"ON","Dimmer":30,"Color":"4D4D4D0000","HSBColor":"0,0,30","Channel":[30,30,30,0,0]}`,
		"Color FF0000": `{"POWER":"ON","Dimmer":100,"Color":"FF00000000","HSBColor":"0,100,100","Channel":[100,0,0,0,0]}`,
		"CT 370":       `{"POWER":"ON","Dimmer":100,"Color":"0000000000","CT":370}`,
		"CT 153":       `{"POWER":"ON","Dimmer":100,"Color":"0000000000","CT":153}`,
		"CT 500":       `{"POWER":"ON","Dimmer":100,"Color":"0000000000","CT":500}`,
	})
	ctx := context.Background()
	if err := endpoint.(powerctl.Dimmer).SetBrightness(ctx, 30); err != nil {
		t.Fatal(err)
	}
	if err := endpoint.(powerctl.Colorer).SetColor(ctx, powerctl.RGB{R: 255}); err != nil {
		t.Fatal(err)
	}
	temperer := endpoint.(powerctl.ColorTemperer)
	for _, kelvin := range []int{2700, 10000, 1000} {
		if err := temperer.SetColorTemperature(ctx, kelvin); err != nil {
			t.Fatalf("%dK: %v", kelvin, err)
		}
	}
	var commands []string
	for _, request := range log.all() {
		commands = append(commands, requestCommand(t, request))
	}
	want := []string{"Dimmer 30", "Color FF0000", "CT 370", "CT 153", "CT 500"}
	if strings.Join(commands, "|") != strings.Join(want, "|") {
		t.Fatalf("commands = %v, want %v", commands, want)
	}
}

// A Tasmota that does not understand a command, or refuses it for lack of
// auth, still answers 200; only the echoed key proves the setting took.
func TestTasmotaLightSettersRequireEcho(t *testing.T) {
	ctx := context.Background()
	setters := map[string]struct {
		command string
		call    func(powerctl.Endpoint) error
	}{
		"brightness": {"Dimmer 30", func(e powerctl.Endpoint) error { return e.(powerctl.Dimmer).SetBrightness(ctx, 30) }},
		"color":      {"Color FF0000", func(e powerctl.Endpoint) error { return e.(powerctl.Colorer).SetColor(ctx, powerctl.RGB{R: 255}) }},
		"ct":         {"CT 370", func(e powerctl.Endpoint) error { return e.(powerctl.ColorTemperer).SetColorTemperature(ctx, 2700) }},
	}
	replies := map[string]string{
		"unknown command": `{"Command":"Unknown"}`,
		"warning":         `{"WARNING":"Need user=<username>&password=<password>"}`,
		"power only":      `{"POWER":"ON"}`,
	}
	for setterLabel, setter := range setters {
		for replyLabel, reply := range replies {
			endpoint, _ := bulbEndpoint(t, map[string]string{setter.command: reply})
			err := setter.call(endpoint)
			if err == nil {
				t.Errorf("%s with %s reply: want error", setterLabel, replyLabel)
			}
		}
	}
}

func TestTasmotaLightPanicsWhenUndeclared(t *testing.T) {
	server := fakeDevice(t, &requestLog{}, nil)
	endpoint := endpointOf(t, tasmota.New(addressOf(server)), "1")
	calls := map[string]func(){
		"brightness": func() { _ = endpoint.(powerctl.Dimmer).SetBrightness(context.Background(), 10) },
		"color":      func() { _ = endpoint.(powerctl.Colorer).SetColor(context.Background(), powerctl.RGB{}) },
		"ct":         func() { _ = endpoint.(powerctl.ColorTemperer).SetColorTemperature(context.Background(), 2700) },
	}
	for label, call := range calls {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: want panic when capability not declared", label)
				}
			}()
			call()
		}()
	}
}

func TestTasmotaBulbState(t *testing.T) {
	endpoint, log := bulbEndpoint(t, map[string]string{
		"State": `{"POWER":"ON","Dimmer":40,"Color":"FF00000000","CT":370}`,
	})
	state, err := endpoint.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !state.On || state.Brightness == nil || *state.Brightness != 40 {
		t.Errorf("state = %+v", state)
	}
	if state.Color == nil || *state.Color != (powerctl.RGB{R: 255}) {
		t.Errorf("color = %v", state.Color)
	}
	if state.Kelvin == nil || *state.Kelvin != 2703 {
		t.Errorf("kelvin = %v", state.Kelvin)
	}
	if len(log.all()) != 1 {
		t.Errorf("requests = %v, want one State command", log.all())
	}
}

func TestTasmotaBulbStateOff(t *testing.T) {
	endpoint, _ := bulbEndpoint(t, map[string]string{"State": `{"POWER":"OFF","Dimmer":40}`})
	state, err := endpoint.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.On || state.Color != nil || state.Kelvin != nil {
		t.Errorf("state = %+v", state)
	}
}

func TestTasmotaBulbStateMalformed(t *testing.T) {
	for label, body := range map[string]string{
		"no power":   `{"Dimmer":40}`,
		"bad color":  `{"POWER":"ON","Color":"ZZ"}`,
		"bad dimmer": `{"POWER":"ON","Dimmer":"high"}`,
	} {
		endpoint, _ := bulbEndpoint(t, map[string]string{"State": body})
		if _, err := endpoint.State(context.Background()); err == nil {
			t.Errorf("%s: want error", label)
		}
	}
}

func TestTasmotaPowerOnlyStateHasNoLightFields(t *testing.T) {
	log := &requestLog{}
	server := fakeDevice(t, log, map[string]string{
		"Power1":   `{"POWER":"ON"}`,
		"Status 8": `{"StatusSNS":{}}`,
	})
	endpoint := endpointOf(t, tasmota.New(addressOf(server)), "1")
	state, err := endpoint.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Brightness != nil || state.Color != nil || state.Kelvin != nil {
		t.Errorf("state = %+v, want no light fields", state)
	}
}

func requestCommand(t *testing.T, requestURI string) string {
	t.Helper()
	const marker = "cmnd="
	_, after, found := strings.Cut(requestURI, marker)
	if !found {
		t.Fatalf("no cmnd in %q", requestURI)
	}
	decoded, err := url.QueryUnescape(strings.SplitN(after, "&", 2)[0])
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}
