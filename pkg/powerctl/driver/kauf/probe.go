package kauf

import (
	"context"
	"fmt"
	"net/http"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/probesnippet"
)

// probeEntityID is the id ESPHome's web_server reports for the stock KAUF
// light entity.
const probeEntityID = "light-" + DefaultEntity

// Probe asks for the stock light entity. Only the exact entity id counts, so
// another ESPHome device is not mistaken for a KAUF bulb.
func (Driver) Probe(ctx context.Context, client *http.Client, address string) (powerctl.ProbeResult, error) {
	var entity struct {
		ID string `json:"id"`
	}
	controller := New(address, WithHTTPClient(client))
	if err := controller.send(ctx, http.MethodGet, DefaultEntity, "", "", &entity); err != nil {
		if httpx.IsForeignResponse(err) {
			return powerctl.ProbeResult{}, fmt.Errorf("kauf %s: %w", address, powerctl.ErrNotRecognized)
		}
		return powerctl.ProbeResult{}, err
	}
	if entity.ID != probeEntityID {
		return powerctl.ProbeResult{}, fmt.Errorf("kauf %s: %w", address, powerctl.ErrNotRecognized)
	}
	return powerctl.ProbeResult{Type: TypeName, Snippet: probesnippet.Controller(TypeName, address)}, nil
}
