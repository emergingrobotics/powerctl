package netgear

import (
	"context"
	"time"

	gonetgear "github.com/gherlein/go-netgear/pkg/netgear"
)

// poeClient is the slice of go-netgear the driver uses. It exists so tests can
// substitute a fake without a switch on the network.
type poeClient interface {
	IsAuthenticated() bool
	Login(ctx context.Context, password string) error
	EnablePort(ctx context.Context, port int) error
	DisablePort(ctx context.Context, port int) error
	CyclePower(ctx context.Context, ports ...int) error
	PortStatus(ctx context.Context, port int) (*gonetgear.POEPortStatus, error)
	PortSettings(ctx context.Context, port int) (*gonetgear.POEPortSettings, error)
	UpdatePorts(ctx context.Context, updates ...gonetgear.POEPortUpdate) error
	AllStatus(ctx context.Context) ([]gonetgear.POEPortStatus, error)
	Model() string
}

// probeClientFactory builds a client only to read the detected model. The
// timeout bounds the library's own model-detection requests.
type probeClientFactory func(address string, timeout time.Duration) (poeClient, error)

// clientFactory builds a client for one switch. Real factories do network
// model detection, so callers must invoke it lazily. go-netgear's detection
// takes no context, so timeout is the only bound on it.
type clientFactory func(address, cacheDir string, timeout time.Duration) (poeClient, error)

// libraryClient adapts *gonetgear.Client to poeClient.
type libraryClient struct {
	client *gonetgear.Client
}

// newLibraryClient turns off go-netgear's own password lookup so credentials
// only ever come from the variable named in config.
func newLibraryClient(address, cacheDir string, timeout time.Duration) (poeClient, error) {
	options := []gonetgear.ClientOption{
		gonetgear.WithTokenCache(cacheDir),
		gonetgear.WithEnvironmentAuth(false),
	}
	if timeout > 0 {
		options = append(options, gonetgear.WithTimeout(timeout))
	}
	client, err := gonetgear.NewClient(address, options...)
	if err != nil {
		return nil, err
	}
	return libraryClient{client: client}, nil
}

// newProbeClient uses a memory token manager so probing never reads or writes
// the on-disk token cache, and the library's password lookup stays off.
func newProbeClient(address string, timeout time.Duration) (poeClient, error) {
	options := []gonetgear.ClientOption{
		gonetgear.WithTokenManager(gonetgear.NewMemoryTokenManager()),
		gonetgear.WithEnvironmentAuth(false),
	}
	if timeout > 0 {
		options = append(options, gonetgear.WithTimeout(timeout))
	}
	client, err := gonetgear.NewClient(address, options...)
	if err != nil {
		return nil, err
	}
	return libraryClient{client: client}, nil
}

func (c libraryClient) Model() string { return string(c.client.GetModel()) }

func (c libraryClient) IsAuthenticated() bool { return c.client.IsAuthenticated() }

func (c libraryClient) Login(ctx context.Context, password string) error {
	return c.client.Login(ctx, password)
}

func (c libraryClient) EnablePort(ctx context.Context, port int) error {
	return c.client.POE().EnablePort(ctx, port)
}

func (c libraryClient) DisablePort(ctx context.Context, port int) error {
	return c.client.POE().DisablePort(ctx, port)
}

func (c libraryClient) CyclePower(ctx context.Context, ports ...int) error {
	return c.client.POE().CyclePower(ctx, ports...)
}

func (c libraryClient) PortStatus(ctx context.Context, port int) (*gonetgear.POEPortStatus, error) {
	return c.client.POE().GetPortStatus(ctx, port)
}

func (c libraryClient) PortSettings(ctx context.Context, port int) (*gonetgear.POEPortSettings, error) {
	return c.client.POE().GetPortSettings(ctx, port)
}

func (c libraryClient) UpdatePorts(ctx context.Context, updates ...gonetgear.POEPortUpdate) error {
	return c.client.POE().UpdatePort(ctx, updates...)
}

func (c libraryClient) AllStatus(ctx context.Context) ([]gonetgear.POEPortStatus, error) {
	return c.client.POE().GetStatus(ctx)
}
