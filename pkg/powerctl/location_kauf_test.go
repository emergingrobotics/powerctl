package powerctl_test

import (
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/kauf"
)

func kaufManager(t *testing.T, document string) (*powerctl.Manager, error) {
	t.Helper()
	cfg, err := config.ParseConfig([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := powerctl.NewRegistry(kauf.Driver{})
	if err != nil {
		t.Fatal(err)
	}
	return powerctl.New(cfg, registry, powerctl.WithLookup(lookupNothing))
}

func TestEmptyChannelLocationOmitsTheChannel(t *testing.T) {
	manager, err := kaufManager(t, `version: 1
controllers:
  lamp-box:
    type: kauf
    address: 192.168.2.240
things:
  inline-lamp:
    type: kauf
    address: 192.168.2.237
  named-lamp:
    controller: lamp-box
`)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"inline-lamp": "kauf@192.168.2.237",
		"named-lamp":  "lamp-box",
	} {
		thing, err := manager.Thing(name)
		if err != nil {
			t.Fatal(err)
		}
		if thing.Location != want || thing.Channel != "" {
			t.Errorf("%s: location = %q channel = %q, want %q and empty", name, thing.Location, thing.Channel, want)
		}
	}
}

func TestTwoAutoChannelThingsOnOneBulbConflict(t *testing.T) {
	_, err := kaufManager(t, `version: 1
controllers:
  lamp-box:
    type: kauf
    address: 192.168.2.240
things:
  one:
    controller: lamp-box
  two:
    controller: lamp-box
`)
	if err == nil || !strings.Contains(err.Error(), "same channel") {
		t.Fatalf("err = %v, want channel conflict", err)
	}
}
