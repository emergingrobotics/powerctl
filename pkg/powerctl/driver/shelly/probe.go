package shelly

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/probesnippet"
)

// Probe reads /shelly, which both generations serve without authentication
// even when device auth is on, so a 401 here never means "Shelly with auth";
// it means this is not a Shelly. The auth flag in the body drives the
// password_env placeholder instead.
func (Driver) Probe(ctx context.Context, client *http.Client, address string) (powerctl.ProbeResult, error) {
	var identity struct {
		Generation *int   `json:"gen"`
		Type       string `json:"type"`
		Model      string `json:"model"`
		// Gen2+ reports auth_en, Gen1 reports auth.
		AuthEnabled bool `json:"auth_en"`
		AuthLegacy  bool `json:"auth"`
	}
	controller := New(address, WithHTTPClient(client))
	if err := controller.getJSON(ctx, client, "/shelly", "", nil, &identity); err != nil {
		if httpx.IsForeignResponse(err) {
			return powerctl.ProbeResult{}, fmt.Errorf("shelly %s: %w", address, powerctl.ErrNotRecognized)
		}
		return powerctl.ProbeResult{}, err
	}

	// Same discrimination as generation detection: gen >= 2 is Gen2+, a type
	// without gen is Gen1, anything else is not a Shelly.
	var generation int
	var model string
	var authEnabled bool
	switch {
	case identity.Generation != nil && *identity.Generation >= generationTwo:
		generation, model, authEnabled = generationTwo, identity.Model, identity.AuthEnabled
	case identity.Generation == nil && identity.Type != "":
		generation, model, authEnabled = generationOne, identity.Type, identity.AuthLegacy
	default:
		return powerctl.ProbeResult{}, fmt.Errorf("shelly %s: %w", address, powerctl.ErrNotRecognized)
	}

	fields := []probesnippet.Field{probesnippet.Raw("generation", strconv.Itoa(generation))}
	if authEnabled {
		// Gen2+ digest auth always uses the admin user, so only Gen1 needs a
		// configurable username.
		if generation == generationOne {
			fields = append(fields, probesnippet.Scalar("username_env", probesnippet.UsernamePlaceholder))
		}
		fields = append(fields, probesnippet.Scalar("password_env", probesnippet.PasswordPlaceholder))
	}
	return powerctl.ProbeResult{
		Type:    TypeName,
		Model:   model,
		Snippet: probesnippet.Controller(TypeName, address, fields...),
	}, nil
}
