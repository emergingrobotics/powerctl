package shelly

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
)

// gen2Username is fixed by the device: Gen2+ digest auth always uses admin.
const gen2Username = "admin"

// gen2 speaks the Gen2+ RPC API (Switch.Set, Switch.GetStatus) with digest auth.
type gen2 struct{ controller *Controller }

type gen2SetResult struct {
	WasOn *bool `json:"was_on"`
}

type gen2Status struct {
	Output *bool    `json:"output"`
	Power  *float64 `json:"apower"`
}

// client returns a per-call copy so the shared client is never mutated. The
// password resolves lazily, and without password_env the device is open.
func (g gen2) client() (*http.Client, error) {
	password, configured, err := g.controller.credentials.Password()
	if err != nil {
		return nil, fmt.Errorf("shelly %s: %w", g.controller.address, err)
	}
	if !configured {
		return g.controller.httpClient, nil
	}
	authenticated := *g.controller.httpClient
	authenticated.Transport = &httpx.DigestTransport{
		Base:     g.controller.httpClient.Transport,
		Username: gen2Username,
		Password: password,
	}
	return &authenticated, nil
}

func (g gen2) call(ctx context.Context, method, rawQuery string, target any) error {
	client, err := g.client()
	if err != nil {
		return err
	}
	return g.controller.getJSON(ctx, client, "/rpc/"+method, rawQuery, nil, target)
}

func (g gen2) set(ctx context.Context, rawQuery string) error {
	var result gen2SetResult
	if err := g.call(ctx, "Switch.Set", rawQuery, &result); err != nil {
		return err
	}
	if result.WasOn == nil {
		return fmt.Errorf("shelly %s: Switch.Set response has no was_on field", g.controller.address)
	}
	return nil
}

func (g gen2) setPower(ctx context.Context, channel int, on bool) error {
	return g.set(ctx, fmt.Sprintf("id=%d&on=%t", channel, on))
}

func (g gen2) state(ctx context.Context, channel int) (powerctl.State, error) {
	var status gen2Status
	if err := g.call(ctx, "Switch.GetStatus", fmt.Sprintf("id=%d", channel), &status); err != nil {
		return powerctl.State{}, err
	}
	if status.Output == nil {
		return powerctl.State{}, fmt.Errorf("shelly %s: Switch.GetStatus response has no output field", g.controller.address)
	}
	return powerctl.State{On: *status.Output, PowerW: status.Power}, nil
}

func (g gen2) cycle(ctx context.Context, channel int, offFor time.Duration) error {
	return g.set(ctx, fmt.Sprintf("id=%d&on=false&toggle_after=%d", channel, timerSeconds(offFor)))
}

func (g gen2) check(ctx context.Context, channel int) error {
	_, err := g.state(ctx, channel)
	return err
}
