package shelly

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
)

// gen1 speaks the Gen1 REST API (/relay/<ch>, /meter/<ch>) with basic auth.
type gen1 struct{ controller *Controller }

type gen1Relay struct {
	IsOn *bool `json:"ison"`
}

type gen1Meter struct {
	Power *float64 `json:"power"`
}

// basicAuth resolves lazily so a missing variable only fails this device. Basic
// auth needs both halves, and a lone half is a config mistake worth naming.
func (g gen1) basicAuth() (func(*http.Request), error) {
	password, passwordConfigured, err := g.controller.credentials.Password()
	if err != nil {
		return nil, fmt.Errorf("shelly %s: %w", g.controller.address, err)
	}
	username, usernameConfigured, err := g.controller.credentials.Username()
	if err != nil {
		return nil, fmt.Errorf("shelly %s: %w", g.controller.address, err)
	}
	switch {
	case !passwordConfigured && !usernameConfigured:
		return nil, nil
	case !usernameConfigured:
		return nil, fmt.Errorf("shelly %s: Gen1 basic auth needs username_env as well as password_env", g.controller.address)
	case !passwordConfigured:
		return nil, fmt.Errorf("shelly %s: Gen1 basic auth needs password_env as well as username_env", g.controller.address)
	}
	return func(request *http.Request) { request.SetBasicAuth(username, password) }, nil
}

func (g gen1) relay(ctx context.Context, channel int, rawQuery string) (gen1Relay, error) {
	prepare, err := g.basicAuth()
	if err != nil {
		return gen1Relay{}, err
	}
	var relay gen1Relay
	path := fmt.Sprintf("/relay/%d", channel)
	if err := g.controller.getJSON(ctx, g.controller.httpClient, path, rawQuery, prepare, &relay); err != nil {
		return gen1Relay{}, err
	}
	if relay.IsOn == nil {
		return gen1Relay{}, fmt.Errorf("shelly %s: %s response has no ison field", g.controller.address, path)
	}
	return relay, nil
}

func (g gen1) setPower(ctx context.Context, channel int, on bool) error {
	turn := "off"
	if on {
		turn = "on"
	}
	relay, err := g.relay(ctx, channel, "turn="+turn)
	if err != nil {
		return err
	}
	if *relay.IsOn != on {
		return fmt.Errorf("shelly %s: relay %d reports ison=%t after turn=%s", g.controller.address, channel, *relay.IsOn, turn)
	}
	return nil
}

func (g gen1) state(ctx context.Context, channel int) (powerctl.State, error) {
	relay, err := g.relay(ctx, channel, "")
	if err != nil {
		return powerctl.State{}, err
	}
	state := powerctl.State{On: *relay.IsOn}

	prepare, err := g.basicAuth()
	if err != nil {
		return powerctl.State{}, err
	}
	var meter gen1Meter
	path := fmt.Sprintf("/meter/%d", channel)
	err = g.controller.getJSON(ctx, g.controller.httpClient, path, "", prepare, &meter)
	var status *httpx.StatusError
	switch {
	case errors.As(err, &status) && status.Code == http.StatusNotFound:
		// Devices without a meter answer 404; that means power is not reported.
	case err != nil:
		return powerctl.State{}, err
	default:
		state.PowerW = meter.Power
	}
	return state, nil
}

func (g gen1) cycle(ctx context.Context, channel int, offFor time.Duration) error {
	query := fmt.Sprintf("turn=off&timer=%d", timerSeconds(offFor))
	relay, err := g.relay(ctx, channel, query)
	if err != nil {
		return err
	}
	// The relay must be off while the timer runs, otherwise the cycle did nothing.
	if *relay.IsOn {
		return fmt.Errorf("shelly %s: relay %d reports ison=true after %s", g.controller.address, channel, query)
	}
	return nil
}

func (g gen1) check(ctx context.Context, channel int) error {
	_, err := g.relay(ctx, channel, "")
	return err
}
