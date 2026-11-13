package powerctl_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

func checkedControllers(results []powerctl.CheckResult) []string {
	names := make([]string, len(results))
	for index, result := range results {
		names[index] = result.Controller
	}
	return names
}

func TestManagerCheck(t *testing.T) {
	for _, mode := range []struct {
		name    string
		options []powerctltest.DriverOption
		method  string
	}{
		{"checker path", []powerctltest.DriverOption{powerctltest.WithChecker()}, "Check"},
		{"state fallback", nil, "State"},
		{"checker with batching", []powerctltest.DriverOption{powerctltest.WithChecker(), powerctltest.WithBatching()}, "Check"},
	} {
		t.Run(mode.name+" all ok", func(t *testing.T) {
			manager, recorder := newFakeManagerWithDriver(t, mode.options)
			results := manager.Check(t.Context())
			names := checkedControllers(results)
			if !slices.IsSorted(names) || len(names) < 5 {
				t.Fatalf("controllers not sorted or too few: %v", names)
			}
			for _, wanted := range []string{"pro4pm-rack", "shelly-dgx2", "sonoff-bench", "tswitch1", "tswitch16"} {
				if !slices.Contains(names, wanted) {
					t.Errorf("missing controller %s in %v", wanted, names)
				}
			}
			for _, result := range results {
				if result.Err != nil {
					t.Errorf("%s: %v", result.Controller, result.Err)
				}
			}
			for _, call := range recorder.Calls() {
				if call.Method != mode.method {
					t.Errorf("unexpected call %s on %s", call.Method, call.Controller)
				}
			}
		})
	}

	t.Run("channels are sorted and normalized per controller", func(t *testing.T) {
		manager, _ := newFakeManager(t)
		for _, result := range manager.Check(t.Context()) {
			if result.Controller == "tswitch1" && !slices.Equal(result.Channels, []string{"2", "3"}) {
				t.Errorf("tswitch1 channels = %v", result.Channels)
			}
		}
	})

	t.Run("unset credential names the variable", func(t *testing.T) {
		for _, options := range [][]powerctltest.DriverOption{nil, {powerctltest.WithChecker()}} {
			manager, _ := newFakeManagerWithDriver(t, options, powerctl.WithLookup(lookupNothing))
			failed := 0
			for _, result := range manager.Check(t.Context()) {
				if result.Err == nil {
					continue
				}
				failed++
				if result.Controller != "tswitch16" || !strings.Contains(result.Err.Error(), unsetVariable) {
					t.Errorf("%s: unexpected failure %v", result.Controller, result.Err)
				}
			}
			if failed != 1 {
				t.Errorf("failed controllers = %d, want 1", failed)
			}
		}
	})

	t.Run("first channel error fails the controller", func(t *testing.T) {
		boom := errors.New("boom")
		for _, options := range [][]powerctltest.DriverOption{nil, {powerctltest.WithChecker()}} {
			manager, recorder := newFakeManagerWithDriver(t, options)
			recorder.Fail("tswitch1", "3", boom)
			for _, result := range manager.Check(t.Context()) {
				if got := errors.Is(result.Err, boom); got != (result.Controller == "tswitch1") {
					t.Errorf("%s: Err = %v", result.Controller, result.Err)
				}
			}
		}
	})

	t.Run("controller timeout applies", func(t *testing.T) {
		manager, recorder := newFakeManagerWithDriver(t, []powerctltest.DriverOption{powerctltest.WithChecker()}, powerctl.WithTimeout(20*time.Millisecond))
		recorder.Block("tswitch1", "2")
		for _, result := range manager.Check(t.Context()) {
			if (result.Err != nil) != (result.Controller == "tswitch1") {
				t.Errorf("%s: Err = %v", result.Controller, result.Err)
			}
		}
	})

	t.Run("concurrency is bounded", func(t *testing.T) {
		manager, recorder := newFakeManagerWithDriver(t, []powerctltest.DriverOption{powerctltest.WithChecker()}, powerctl.WithConcurrency(2))
		recorder.SetDelay(20 * time.Millisecond)
		manager.Check(t.Context())
		// Overlap is up to the scheduler, so only the bound is certain.
		if got := recorder.MaxConcurrentOverall(); got < 1 || got > 2 {
			t.Errorf("max concurrent = %d, want 1 or 2", got)
		}
	})
}
