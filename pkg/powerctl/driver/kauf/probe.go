package kauf

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/probesnippet"
)

// Probe recognizes a KAUF bulb by a kauf_bulb light entity in the ESPHome
// event stream, so another ESPHome device is not mistaken for one and both
// old and current firmware are covered.
func (Driver) Probe(ctx context.Context, client *http.Client, address string) (powerctl.ProbeResult, error) {
	controller := New(address, WithHTTPClient(client))
	entity, err := controller.discoverEntity(ctx)
	if errors.Is(err, errNoLight) || httpx.IsForeignResponse(err) {
		return powerctl.ProbeResult{}, fmt.Errorf("kauf %s: %w", address, powerctl.ErrNotRecognized)
	}
	if err != nil {
		return powerctl.ProbeResult{}, err
	}
	// A comment, not a channel: discovery finds the entity again at run time,
	// and a pinned channel would break when the bulb is replaced.
	snippet := probesnippet.Controller(TypeName, address, probesnippet.Raw("# discovered entity", entity))
	return powerctl.ProbeResult{Type: TypeName, Snippet: snippet}, nil
}
