// Package netgear drives PoE ports on Netgear smart switches through
// go-netgear. "Off" means PoE disabled on the port; the data link stays up.
package netgear

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	gonetgear "github.com/gherlein/go-netgear/pkg/netgear"
)

const (
	TypeName = "netgear"

	firstPort = 1
)

// Driver is the powerctl.Driver for Netgear PoE switches.
type Driver struct {
	factory      clientFactory
	probeFactory probeClientFactory
}

// newDriverWithFactory lets tests inject a fake client.
func newDriverWithFactory(factory clientFactory) Driver { return Driver{factory: factory} }

func (d Driver) clientFactory() clientFactory {
	if d.factory == nil {
		return newLibraryClient
	}
	return d.factory
}

func (Driver) Type() string { return TypeName }

func (Driver) ValidateController(spec config.ControllerSpec) error {
	switch {
	case spec.Address == "":
		return fmt.Errorf("controller %q: netgear requires an address", spec.Name)
	case spec.PasswordEnv == "":
		return fmt.Errorf("controller %q: netgear requires password_env", spec.Name)
	case spec.UsernameEnv != "":
		return fmt.Errorf("controller %q: username_env does not apply to netgear", spec.Name)
	case spec.Generation != "":
		return fmt.Errorf("controller %q: generation does not apply to netgear", spec.Name)
	case spec.URLScheme != "":
		return fmt.Errorf("controller %q: url_scheme does not apply to netgear", spec.Name)
	case len(spec.Capabilities) > 0:
		return fmt.Errorf("controller %q: capabilities do not apply to netgear", spec.Name)
	}
	return nil
}

func (Driver) NormalizeChannel(spec config.ControllerSpec, channel string) (string, error) {
	port, err := parseChannel(channel)
	if err != nil {
		return "", fmt.Errorf("controller %q: %w", spec.Name, err)
	}
	return strconv.Itoa(port), nil
}

func (Driver) Capabilities(config.ControllerSpec, string) powerctl.CapabilitySet {
	return powerctl.NewCapabilitySet(powerctl.CapPower, powerctl.CapCycle)
}

// Open does no network I/O: the client is built on first use.
func (d Driver) Open(spec config.ControllerSpec, driverEnv powerctl.DriverEnv) (powerctl.Controller, error) {
	if err := d.ValidateController(spec); err != nil {
		return nil, err
	}
	clock := driverEnv.Clock
	if clock == nil {
		clock = powerctl.RealClock{}
	}
	return &Controller{
		address:     spec.Address,
		cacheDir:    driverEnv.CacheDir,
		timeout:     driverEnv.Timeout,
		credentials: driverEnv.Credentials,
		clock:       clock,
		factory:     d.clientFactory(),
	}, nil
}

// parseChannel accepts a 1-based PoE port number.
func parseChannel(channel string) (int, error) {
	port, err := strconv.ParseUint(channel, 10, 31)
	if err != nil || port < firstPort {
		return 0, fmt.Errorf("netgear channel %q must be a positive port number", channel)
	}
	return int(port), nil
}

// Controller is one switch. Operations are serialized because the switch
// serves a single web session.
type Controller struct {
	address     string
	cacheDir    string
	timeout     time.Duration
	credentials credentials.Credentials
	clock       powerctl.Clock
	factory     clientFactory

	mutex  sync.Mutex
	client poeClient
}

func (c *Controller) Endpoint(channel string) (powerctl.Endpoint, error) {
	port, err := parseChannel(channel)
	if err != nil {
		return nil, err
	}
	return &endpoint{controller: c, port: port}, nil
}

// SetPowerMany switches every channel with one UpdatePorts call, so the
// outcome is the same for all of them, and a switch that cannot be reached
// costs one client construction for the whole batch rather than one per port.
// Single-port operations each retry construction: they are serialized by the
// controller lock and each bounded by the timeout, and caching a failure would
// keep a long-lived Manager from recovering once the switch is back.
func (c *Controller) SetPowerMany(ctx context.Context, channels []string, on bool) map[string]error {
	results := make(map[string]error, len(channels))
	updates := make([]gonetgear.POEPortUpdate, 0, len(channels))
	valid := make([]string, 0, len(channels))
	for _, channel := range channels {
		port, err := parseChannel(channel)
		if err != nil {
			results[channel] = err
			continue
		}
		enabled := on
		updates = append(updates, gonetgear.POEPortUpdate{PortID: port, Enabled: &enabled})
		valid = append(valid, channel)
	}
	if len(updates) == 0 {
		return results
	}
	err := c.run(ctx, func(client poeClient) error { return client.UpdatePorts(ctx, updates...) })
	for _, channel := range valid {
		results[channel] = err
	}
	return results
}

// run executes operation under the controller lock, building the client and
// logging in as needed. A single expired-session error triggers one fresh
// login, which also overwrites the stale cached token, and one retry.
func (c *Controller) run(ctx context.Context, operation func(poeClient) error) error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	client, err := c.readyClient(ctx)
	if err != nil {
		return err
	}
	err = operation(client)
	if !errors.Is(err, gonetgear.ErrSessionExpired) {
		return c.wrap(err)
	}
	if err := c.login(ctx, client); err != nil {
		return err
	}
	return c.wrap(operation(client))
}

func (c *Controller) wrap(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("netgear %s: %w", c.address, err)
}

// readyClient resolves the password before building the client so a missing
// variable never triggers network detection.
func (c *Controller) readyClient(ctx context.Context) (poeClient, error) {
	password, configured, err := c.credentials.Password()
	if err != nil {
		return nil, fmt.Errorf("netgear %s: %w", c.address, err)
	}
	if !configured {
		return nil, fmt.Errorf("netgear %s: password_env is not configured", c.address)
	}
	if c.client == nil {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("netgear %s: connect: %w", c.address, err)
		}
		client, err := c.factory(c.address, c.cacheDir, c.timeout)
		if err != nil {
			return nil, fmt.Errorf("netgear %s: connect: %w", c.address, err)
		}
		c.client = client
	}
	if !c.client.IsAuthenticated() {
		if err := c.client.Login(ctx, password); err != nil {
			return nil, fmt.Errorf("netgear %s: login: %w", c.address, err)
		}
	}
	return c.client, nil
}

func (c *Controller) login(ctx context.Context, client poeClient) error {
	password, _, err := c.credentials.Password()
	if err != nil {
		return fmt.Errorf("netgear %s: %w", c.address, err)
	}
	if err := client.Login(ctx, password); err != nil {
		return fmt.Errorf("netgear %s: re-login: %w", c.address, err)
	}
	return nil
}

type endpoint struct {
	controller *Controller
	port       int
}

func (e *endpoint) SetPower(ctx context.Context, on bool) error {
	return e.controller.run(ctx, func(client poeClient) error {
		if on {
			return client.EnablePort(ctx, e.port)
		}
		return client.DisablePort(ctx, e.port)
	})
}

func (e *endpoint) State(ctx context.Context) (powerctl.State, error) {
	var state powerctl.State
	err := e.controller.run(ctx, func(client poeClient) error {
		settings, err := client.PortSettings(ctx, e.port)
		if err != nil {
			return err
		}
		status, err := client.PortStatus(ctx, e.port)
		if err != nil {
			return err
		}
		watts := status.PowerW
		state = powerctl.State{On: settings.Enabled, PowerW: &watts}
		return nil
	})
	return state, err
}

// Cycle with offFor of 0 uses the switch's own cycle command. Otherwise the
// port is disabled, held off for offFor, and enabled. The lock is not held
// across the wait.
func (e *endpoint) Cycle(ctx context.Context, offFor time.Duration) error {
	if offFor == 0 {
		return e.controller.run(ctx, func(client poeClient) error { return client.CyclePower(ctx, e.port) })
	}
	if err := e.SetPower(ctx, false); err != nil {
		return err
	}
	if err := e.controller.clock.Sleep(ctx, offFor); err != nil {
		return e.leftDisabled(err)
	}
	if err := e.SetPower(ctx, true); err != nil {
		return e.leftDisabled(err)
	}
	return nil
}

// leftDisabled marks a cycle that stopped after disabling the port, so the
// user knows the device behind it is still unpowered.
func (e *endpoint) leftDisabled(err error) error {
	return fmt.Errorf("cycle port %d: port left disabled: %w", e.port, err)
}

// Check logs in if needed, then requires AllStatus to list every port. The
// error names all missing ports so one run shows the whole mistake.
func (c *Controller) Check(ctx context.Context, channels []string) error {
	return c.run(ctx, func(client poeClient) error {
		statuses, err := client.AllStatus(ctx)
		if err != nil {
			return err
		}
		present := make(map[int]bool, len(statuses))
		for _, status := range statuses {
			present[status.PortID] = true
		}
		var missing []string
		for _, channel := range channels {
			port, err := parseChannel(channel)
			if err != nil {
				return err
			}
			if !present[port] {
				missing = append(missing, fmt.Sprintf("port %d", port))
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("switch reports %d ports but config uses missing %s", len(statuses), strings.Join(missing, ", "))
		}
		return nil
	})
}
