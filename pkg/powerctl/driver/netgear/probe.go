package netgear

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/probesnippet"
	gonetgear "github.com/gherlein/go-netgear/pkg/netgear"
)

func (d Driver) probeClientFactory() probeClientFactory {
	if d.probeFactory == nil {
		return newProbeClient
	}
	return d.probeFactory
}

// Probe lets go-netgear detect the model from the switch's web pages. The
// library does its own HTTP, so only the client's timeout is honored, not its
// transport or the context.
func (d Driver) Probe(_ context.Context, client *http.Client, address string) (powerctl.ProbeResult, error) {
	switchClient, err := d.probeClientFactory()(address, client.Timeout)
	if errors.Is(err, gonetgear.ErrModelNotDetected) {
		return powerctl.ProbeResult{}, fmt.Errorf("netgear %s: %w", address, powerctl.ErrNotRecognized)
	}
	if err != nil {
		return powerctl.ProbeResult{}, fmt.Errorf("netgear %s: %w", address, err)
	}
	return powerctl.ProbeResult{
		Type:  TypeName,
		Model: switchClient.Model(),
		Snippet: probesnippet.Controller(TypeName, address,
			probesnippet.Scalar("password_env", probesnippet.PasswordPlaceholder)),
	}, nil
}
