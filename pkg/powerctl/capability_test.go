package powerctl_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/powerctltest"
)

func TestCapabilitySet(t *testing.T) {
	set := powerctl.NewCapabilitySet(powerctl.CapPower, powerctl.CapColorTemp)
	if !set.Has(powerctl.CapPower) || set.Has(powerctl.CapColor) {
		t.Fatalf("unexpected membership: %v", set.Names())
	}
	if got, want := set.Names(), []string{"power", "ct"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Names() = %v, want %v", got, want)
	}
	all := powerctl.NewCapabilitySet(powerctl.CapColorTemp, powerctl.CapColor, powerctl.CapBrightness, powerctl.CapCycle, powerctl.CapPower)
	if got, want := all.Names(), []string{"power", "cycle", "brightness", "color", "ct"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Names() = %v, want %v", got, want)
	}
	if got := powerctl.NewCapabilitySet().Names(); len(got) != 0 {
		t.Fatalf("empty set names = %v", got)
	}
}

func TestParseCapabilityName(t *testing.T) {
	capability, err := powerctl.ParseCapabilityName("ct")
	if err != nil || capability != powerctl.CapColorTemp {
		t.Fatalf("ct: %v, %v", capability, err)
	}
	for _, name := range []string{"power", "brightness", "color"} {
		if _, err := powerctl.ParseCapabilityName(name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"cycle", "", "bogus"} {
		if _, err := powerctl.ParseCapabilityName(name); err == nil {
			t.Fatalf("%q: expected error", name)
		}
	}
}

func TestRegistry(t *testing.T) {
	registry, err := powerctl.NewRegistry(powerctltest.NewDriver(powerctltest.NewRecorder()))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Lookup("fake"); !ok {
		t.Fatal("fake not found")
	}
	if _, ok := registry.Lookup("nope"); ok {
		t.Fatal("nope found")
	}
	recorder := powerctltest.NewRecorder()
	_, err = powerctl.NewRegistry(powerctltest.NewDriver(recorder), powerctltest.NewDriver(recorder))
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
	if err := registry.Add(powerctltest.NewDriver(recorder, powerctltest.WithTypeName("other"))); err != nil {
		t.Fatal(err)
	}
	if err := registry.Add(powerctltest.NewDriver(recorder)); err == nil {
		t.Fatal("expected duplicate on Add")
	}
}

func TestParseCapabilityNameIsCaseInsensitive(t *testing.T) {
	for name, want := range map[string]powerctl.Capability{
		"CT": powerctl.CapColorTemp, "Power": powerctl.CapPower, "BRIGHTNESS": powerctl.CapBrightness, "Color": powerctl.CapColor,
	} {
		got, err := powerctl.ParseCapabilityName(name)
		if err != nil || got != want {
			t.Errorf("ParseCapabilityName(%q) = %v, %v", name, got, err)
		}
	}
	if _, err := powerctl.ParseCapabilityName("Cycle"); err == nil {
		t.Error("Cycle accepted")
	}
}
