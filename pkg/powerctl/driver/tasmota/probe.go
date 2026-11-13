package tasmota

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/probesnippet"
)

// Probe runs "Status 0". A Tasmota with a web password answers 401 on /cm and
// nothing else about the device is readable, so a 401 is taken as "Tasmota
// with auth" and the snippet gets the password placeholder. That is a
// heuristic: any other host that password-protects /cm is indistinguishable,
// which is why Probe runs after Shelly, whose /shelly is never protected.
func (Driver) Probe(ctx context.Context, client *http.Client, address string) (powerctl.ProbeResult, error) {
	controller := New(address, WithHTTPClient(client))
	response, err := controller.command(ctx, "Status 0")
	var status *httpx.StatusError
	switch {
	case errors.As(err, &status) && status.Code == http.StatusUnauthorized:
		return powerctl.ProbeResult{
			Type: TypeName,
			Snippet: probesnippet.Controller(TypeName, address,
				probesnippet.Scalar("password_env", probesnippet.PasswordPlaceholder)),
		}, nil
	case err != nil && httpx.IsForeignResponse(err):
		return powerctl.ProbeResult{}, fmt.Errorf("tasmota %s: %w", address, powerctl.ErrNotRecognized)
	case err != nil:
		return powerctl.ProbeResult{}, err
	}

	reported, isObject := response["StatusSTS"].(map[string]any)
	if !isObject {
		return powerctl.ProbeResult{}, fmt.Errorf("tasmota %s: %w", address, powerctl.ErrNotRecognized)
	}
	var model string
	if module, isObject := response["Status"].(map[string]any); isObject {
		model, _ = module["DeviceName"].(string)
	}

	fields := []probesnippet.Field{}
	if capabilities := capabilitiesFrom(reported); len(capabilities) > 0 {
		fields = append(fields, probesnippet.Raw("capabilities", "["+strings.Join(capabilities, ", ")+"]"))
	}
	return powerctl.ProbeResult{
		Type:    TypeName,
		Model:   model,
		Snippet: probesnippet.Controller(TypeName, address, fields...),
	}, nil
}

// capabilitiesFrom suggests a capabilities line only for bulbs; a plain relay
// takes the config default of power. Names follow the spec's example order.
func capabilitiesFrom(statusSTS map[string]any) []string {
	_, hasDimmer := statusSTS["Dimmer"]
	_, hasColorTemperature := statusSTS["CT"]
	hasColor := false
	if text, isText := statusSTS["Color"].(string); isText && len(text) >= colorHexDigits {
		_, err := strconv.ParseUint(text[:colorHexDigits], hexBase, 32)
		hasColor = err == nil
	}
	if !hasDimmer && !hasColor && !hasColorTemperature {
		return nil
	}
	capabilities := []string{"power"}
	if hasDimmer {
		capabilities = append(capabilities, "brightness")
	}
	if hasColor {
		capabilities = append(capabilities, "color")
	}
	if hasColorTemperature {
		capabilities = append(capabilities, "ct")
	}
	return capabilities
}
