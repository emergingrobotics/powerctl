// Package all builds the registry holding every built-in driver. It lives
// apart from powerctl because drivers import powerctl.
package all

import (
	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/kauf"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/netgear"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/shelly"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/tasmota"
)

// Registry panics on a registration error because that is a programming bug.
func Registry() *powerctl.Registry {
	registry, err := powerctl.NewRegistry(shelly.Driver{}, tasmota.Driver{}, netgear.Driver{}, kauf.Driver{})
	if err != nil {
		panic(err)
	}
	return registry
}
