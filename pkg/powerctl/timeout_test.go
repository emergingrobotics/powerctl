package powerctl_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

// newManagerWithControllerTimeout builds the fake manager with tswitch16 given
// its own timeout in config.
func newManagerWithControllerTimeout(t *testing.T, timeout time.Duration, options ...powerctl.Option) (*powerctl.Manager, *powerctltest.Recorder) {
	t.Helper()
	cfg := loadFixture(t)
	spec := cfg.Controllers["tswitch16"]
	spec.Timeout = timeout
	cfg.Controllers["tswitch16"] = spec
	recorder := powerctltest.NewRecorder()
	defaults := []powerctl.Option{powerctl.WithClock(&powerctltest.Clock{}), powerctl.WithLookup(lookupWithUnset)}
	manager, err := powerctl.New(cfg, fakeRegistry(t, recorder), append(defaults, options...)...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return manager, recorder
}

func TestControllerTimeoutBoundsItsOperations(t *testing.T) {
	// The fixture's default is seconds; only tswitch16's own timeout can make
	// the blocked call fail this fast.
	manager, recorder := newManagerWithControllerTimeout(t, 50*time.Millisecond)
	recorder.Block("tswitch16", "11")
	started := time.Now()
	report := do(t, manager, "ls445", powerctl.On(), powerctl.Authorization{})
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("Do took %s, want the 50ms controller timeout to apply", elapsed)
	}
	if err := resultFor(t, report, "ls445").Err; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ls445 err = %v, want DeadlineExceeded", err)
	}
}

func TestExplicitTimeoutOverridesControllerTimeout(t *testing.T) {
	manager, recorder := newManagerWithControllerTimeout(t, time.Hour, powerctl.WithTimeout(50*time.Millisecond))
	recorder.Block("tswitch16", "11")
	started := time.Now()
	report := do(t, manager, "ls445", powerctl.On(), powerctl.Authorization{})
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("Do took %s, want WithTimeout to override the controller's hour", elapsed)
	}
	if err := resultFor(t, report, "ls445").Err; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ls445 err = %v, want DeadlineExceeded", err)
	}
}
