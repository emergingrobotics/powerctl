package all_test

import (
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/all"
)

func TestAllRegistry(t *testing.T) {
	registry := all.Registry()
	for _, name := range []string{"shelly", "tasmota", "netgear", "kauf"} {
		driver, found := registry.Lookup(name)
		if !found || driver.Type() != name {
			t.Errorf("Lookup(%q) = %v, %v", name, driver, found)
		}
	}
}
