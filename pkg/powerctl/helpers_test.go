package powerctl_test

import (
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

const (
	fixtureConfigPath = "testdata/fake.yaml"
	unsetVariable     = "PCTL_TEST_UNSET"
)

// lookupWithUnset reports every variable as unset except PCTL_TEST_UNSET, so
// default test managers have no unset credentials.
func lookupWithUnset(name string) (string, bool) {
	if name == unsetVariable {
		return "dummy", true
	}
	return "", false
}

// lookupNothing reports every variable as unset.
func lookupNothing(string) (string, bool) { return "", false }

func loadFixture(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load(config.Paths{Config: fixtureConfigPath})
	if err != nil {
		t.Fatalf("load fixture: %v", err)
	}
	return cfg
}

func fakeRegistry(t *testing.T, recorder *powerctltest.Recorder, driverOptions ...powerctltest.DriverOption) *powerctl.Registry {
	t.Helper()
	registry, err := powerctl.NewRegistry(powerctltest.NewDriver(recorder, driverOptions...))
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	return registry
}

// newFakeManager builds a Manager over the fixture and the fake driver. Later
// options override the defaults (instant clock, lookup with PCTL_TEST_UNSET set).
func newFakeManager(t *testing.T, options ...powerctl.Option) (*powerctl.Manager, *powerctltest.Recorder) {
	t.Helper()
	return newFakeManagerWithDriver(t, nil, options...)
}

// newFakeManagerWithDriver also takes fake driver options such as WithNativeCycle.
func newFakeManagerWithDriver(t *testing.T, driverOptions []powerctltest.DriverOption, options ...powerctl.Option) (*powerctl.Manager, *powerctltest.Recorder) {
	t.Helper()
	recorder := powerctltest.NewRecorder()
	defaults := []powerctl.Option{powerctl.WithClock(&powerctltest.Clock{}), powerctl.WithLookup(lookupWithUnset)}
	manager, err := powerctl.New(loadFixture(t), fakeRegistry(t, recorder, driverOptions...), append(defaults, options...)...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return manager, recorder
}
