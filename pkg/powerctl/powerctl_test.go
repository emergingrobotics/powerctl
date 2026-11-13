package powerctl_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

func TestNewValidFixture(t *testing.T) {
	recorder := powerctltest.NewRecorder()
	manager, err := powerctl.New(loadFixture(t), fakeRegistry(t, recorder), powerctl.WithLookup(lookupNothing))
	if err != nil {
		t.Fatal(err)
	}
	thing, err := manager.Thing("XT5")
	if err != nil {
		t.Fatal(err)
	}
	if thing.Name != "xt5i" || thing.Location != "tswitch1:2" || !thing.Capabilities.Has(powerctl.CapCycle) {
		t.Errorf("xt5i = %+v", thing)
	}
	lamp, err := manager.Thing("desk-lamp")
	if err != nil {
		t.Fatal(err)
	}
	if lamp.Location != "fake@192.168.1.60/0" {
		t.Errorf("lamp location = %q", lamp.Location)
	}
	if !lamp.Capabilities.Has(powerctl.CapColor) || lamp.DefaultOn == nil {
		t.Errorf("lamp = %+v", lamp)
	}
	if got := manager.UnsetCredentials(); !slices.Equal(got, []string{unsetVariable}) {
		t.Errorf("UnsetCredentials = %v", got)
	}
	if calls := recorder.Calls(); len(calls) != 0 {
		t.Errorf("New made calls: %v", calls)
	}
}

func TestThingsSortedAndGroupRejected(t *testing.T) {
	manager, _ := newFakeManager(t)
	things := manager.Things()
	if len(things) != 9 || !slices.IsSortedFunc(things, func(a, b powerctl.Thing) int { return strings.Compare(a.Name, b.Name) }) {
		t.Errorf("Things = %d entries, sorted wrong", len(things))
	}
	if _, err := manager.Thing("bench"); err == nil {
		t.Error("group accepted as thing")
	}
	if _, err := manager.Thing("nope"); err == nil {
		t.Error("unknown name accepted")
	}
	if got := manager.UnsetCredentials(); len(got) != 0 {
		t.Errorf("UnsetCredentials with default lookup = %v", got)
	}
}

func TestEndpointCachesControllerAndBuildsEnv(t *testing.T) {
	cacheDir := t.TempDir()
	clock := &powerctltest.Clock{}
	const operationTimeout = 3 * time.Second
	manager, recorder := newFakeManager(t, powerctl.WithCacheDir(cacheDir), powerctl.WithClock(clock), powerctl.WithTimeout(operationTimeout))
	first, err := manager.Endpoint("xt5i")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Endpoint("hd225"); err != nil {
		t.Fatal(err)
	}
	if err := first.SetPower(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if opens := recorder.Opens("tswitch1"); opens != 1 {
		t.Errorf("tswitch1 opened %d times, want 1", opens)
	}
	driverEnv := recorder.LastDriverEnv("tswitch1")
	if driverEnv.CacheDir != filepath.Join(cacheDir, "fake") {
		t.Errorf("CacheDir = %q", driverEnv.CacheDir)
	}
	if driverEnv.Transition != manager.Config().Defaults.Transition {
		t.Errorf("Transition = %v", driverEnv.Transition)
	}
	if driverEnv.Timeout != operationTimeout {
		t.Errorf("Timeout = %v, want %v", driverEnv.Timeout, operationTimeout)
	}
	if driverEnv.Clock != powerctl.Clock(clock) {
		t.Error("clock is not the Manager's clock")
	}
	if driverEnv.HTTPClient == nil || driverEnv.Logger == nil {
		t.Error("missing HTTP client or logger")
	}
}

func TestEndpointUnsetCredentialFailsOnlyThatController(t *testing.T) {
	recorder := powerctltest.NewRecorder()
	manager, err := powerctl.New(loadFixture(t), fakeRegistry(t, recorder), powerctl.WithLookup(lookupNothing))
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := manager.Endpoint("ls445")
	if err != nil {
		t.Fatal(err)
	}
	if err := endpoint.SetPower(t.Context(), true); err == nil || !strings.Contains(err.Error(), unsetVariable) {
		t.Errorf("err = %v", err)
	}
}

func mutateFixture(t *testing.T, mutate func(*config.Config)) error {
	t.Helper()
	cfg := loadFixture(t)
	mutate(cfg)
	_, err := powerctl.New(cfg, fakeRegistry(t, powerctltest.NewRecorder()))
	return err
}

func TestNewRejects(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*config.Config)
		message string
	}{
		{"unknown controller type", func(c *config.Config) {
			spec := c.Controllers["tswitch1"]
			spec.Type = "nope"
			c.Controllers["tswitch1"] = spec
		}, "unknown type"},
		{"same channel", func(c *config.Config) {
			thing := c.Things["hd225"]
			thing.Channel = "2"
			c.Things["hd225"] = thing
		}, "same channel"},
		{"color raw value", func(c *config.Config) { c.Colors["#fff"] = config.ColorSpec{Kelvin: 3000} }, "raw value"},
		{"level named zero", func(c *config.Config) { c.Levels["0"] = 40 }, "raw value"},
		{"level named 101", func(c *config.Config) { c.Levels["101"] = 40 }, "raw value"},
		{"color named out-of-range kelvin", func(c *config.Config) { c.Colors["20000k"] = config.ColorSpec{Kelvin: 3000} }, "raw value"},
		{"level raw value", func(c *config.Config) { c.Levels["40%"] = 40 }, "raw value"},
		{"color and level", func(c *config.Config) {
			c.Colors["soft"] = config.ColorSpec{Kelvin: 3000}
			c.Levels["soft"] = 30
		}, "both a color and a level"},
		{"default_on color without capability", func(c *config.Config) {
			thing := c.Things["shelf-light"]
			thing.DefaultOn = &config.DefaultOn{Color: "red"}
			c.Things["shelf-light"] = thing
		}, "capability"},
		{"default_on level without capability", func(c *config.Config) {
			thing := c.Things["shelf-light"]
			thing.DefaultOn = &config.DefaultOn{Level: "half"}
			c.Things["shelf-light"] = thing
		}, "capability"},
		{"step lacks capability", func(c *config.Config) {
			bench := c.Groups["bench"]
			bench.Actions["glow"] = config.GroupAction{Name: "glow", Steps: []config.Step{{Target: "lab-players", Action: "warm"}}}
			c.Groups["bench"] = bench
		}, "capability"},
		{"unknown step action", func(c *config.Config) {
			bench := c.Groups["bench"]
			bench.Actions["glow"] = config.GroupAction{Name: "glow", Steps: []config.Step{{Target: "lab-players", Action: "dance"}}}
			c.Groups["bench"] = bench
		}, "dance"},
		{"level out of range", func(c *config.Config) { c.Levels["bright"] = 101 }, "bright"},
		{"level zero", func(c *config.Config) { c.Levels["dark"] = 0 }, "dark"},
		{"kelvin out of range", func(c *config.Config) { c.Colors["icy"] = config.ColorSpec{Kelvin: 20000} }, "icy"},
		{"bad rgb", func(c *config.Config) { c.Colors["murky"] = config.ColorSpec{RGB: "banana"} }, "murky"},
		{"bad hsb", func(c *config.Config) { c.Colors["hazy"] = config.ColorSpec{HSB: "hsb(999,1,1)"} }, "hazy"},
		{"unknown default_on level", func(c *config.Config) {
			thing := c.Things["desk-lamp"]
			thing.DefaultOn = &config.DefaultOn{Level: "mystery"}
			c.Things["desk-lamp"] = thing
		}, "mystery"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := mutateFixture(t, test.mutate)
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Errorf("err = %v, want substring %q", err, test.message)
			}
		})
	}
}

func TestNewJoinsAllErrors(t *testing.T) {
	err := mutateFixture(t, func(c *config.Config) {
		c.Levels["40%"] = 40
		c.Levels["bright"] = 101
	})
	if err == nil || !strings.Contains(err.Error(), "raw value") || !strings.Contains(err.Error(), "bright") {
		t.Errorf("err = %v", err)
	}
}

func TestBuiltinActionNamesParse(t *testing.T) {
	for _, word := range config.BuiltinActionNames {
		if word == "brightness" || word == "color" {
			continue
		}
		if _, err := powerctl.ParseActionWords([]string{word}); err != nil {
			t.Errorf("%q: %v", word, err)
		}
	}
}

func TestDefaultCacheDirUnavailableIsNotAnError(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")
	manager, recorder := newFakeManager(t)
	if _, err := manager.Endpoint("xt5i"); err != nil {
		t.Fatal(err)
	}
	if got := recorder.LastDriverEnv("tswitch1").CacheDir; got != "" {
		t.Errorf("CacheDir = %q, want empty", got)
	}
}

func TestWithLoggerWrapsDriverHTTPClient(t *testing.T) {
	var buffer bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buffer, nil))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	callerClient := &http.Client{}
	manager, recorder := newFakeManager(t, powerctl.WithLogger(logger), powerctl.WithHTTPClient(callerClient))
	if _, err := manager.Endpoint("xt5i"); err != nil {
		t.Fatal(err)
	}
	client := recorder.LastDriverEnv("tswitch1").HTTPClient
	response, err := client.Get(server.URL + "/x?password=s3cret")
	if err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	logged := buffer.String()
	if !strings.Contains(logged, "http request") || strings.Contains(logged, "s3cret") {
		t.Errorf("request not logged or not redacted: %s", logged)
	}
	if callerClient.Transport != nil {
		t.Error("caller-supplied client was mutated")
	}
}

type markerTransport struct{}

func (markerTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("marker")
}

func TestWithoutLoggerDoesNotWrapHTTPClient(t *testing.T) {
	callerClient := &http.Client{Transport: markerTransport{}}
	manager, recorder := newFakeManager(t, powerctl.WithHTTPClient(callerClient))
	if _, err := manager.Endpoint("xt5i"); err != nil {
		t.Fatal(err)
	}
	if got := recorder.LastDriverEnv("tswitch1").HTTPClient; got != callerClient {
		t.Error("HTTP client was replaced although no logger was supplied")
	}
}
