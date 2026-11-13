package powerctl_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	manager, recorder := newFakeManager(t, powerctl.WithCacheDir(t.TempDir()))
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
	calls := recorder.Calls()
	if len(calls) != 1 || calls[0].Controller != "tswitch1" || calls[0].Channel != "2" {
		t.Errorf("calls = %v", calls)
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

func TestDefaultCacheDirIsLazy(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cacheHome)
	manager, _ := newFakeManager(t)
	if _, err := manager.Endpoint("xt5i"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cacheHome, "pctl")); err == nil {
		t.Error("Endpoint created the cache directory; drivers own that")
	}
}
