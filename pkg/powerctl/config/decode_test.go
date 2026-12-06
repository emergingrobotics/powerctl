package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustParse(t *testing.T, data []byte) *Config {
	t.Helper()
	cfg, err := ParseConfig(data)
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	return cfg
}

func TestParseConfigVisionExample(t *testing.T) {
	cfg := mustParse(t, readTestdata(t, "vision.yaml"))
	if cfg.Version != 1 || cfg.GroupsFile != "groups.yaml" || cfg.Defaults.Timeout != 5*time.Second {
		t.Fatalf("header wrong: %+v", cfg)
	}
	xt := cfg.Things["xt5i"]
	if xt.Controller != "tswitch1" || xt.Channel != "2" || !reflect.DeepEqual(xt.Aliases, []string{"xt5", "bench-xt"}) {
		t.Fatalf("xt5i wrong: %+v", xt)
	}
	if cfg.Things["dgx2"].Protect != ProtectConfirm {
		t.Fatalf("dgx2 protect = %q", cfg.Things["dgx2"].Protect)
	}
	if cfg.Things["hd225"].Protect != ProtectNever {
		t.Fatalf("hd225 protect = %q", cfg.Things["hd225"].Protect)
	}
	wantInline := ControllerSpec{Name: "desk-lamp", Type: "kauf", Address: "192.168.1.60", Inline: true}
	if got := cfg.Controllers["desk-lamp"]; !reflect.DeepEqual(got, wantInline) {
		t.Fatalf("inline controller = %+v", got)
	}
	lamp := cfg.Things["desk-lamp"]
	if lamp.Controller != "desk-lamp" || lamp.Channel != "kauf_bulb" {
		t.Fatalf("desk-lamp wrong: %+v", lamp)
	}
	if !reflect.DeepEqual(lamp.DefaultOn, &DefaultOn{Level: "half", Color: "warm"}) {
		t.Fatalf("default_on = %+v", lamp.DefaultOn)
	}
	if !reflect.DeepEqual(cfg.Controllers["shelf-light"].Capabilities, []string{"power", "brightness", "color", "ct"}) {
		t.Fatalf("capabilities = %v", cfg.Controllers["shelf-light"].Capabilities)
	}
	if cfg.Controllers["shelly-dgx2"].PasswordEnv != "SHELLY_DGX2_PASSWORD" {
		t.Fatalf("password_env wrong")
	}
	if cfg.Colors["warm"].Kelvin != 2700 || cfg.Colors["brand-purple"].RGB != "#6b2c91" || cfg.Levels["half"] != 50 {
		t.Fatalf("colors/levels wrong")
	}
}

func TestParseConfigCaseInsensitiveNames(t *testing.T) {
	cfg := mustParse(t, []byte(`
version: 1
controllers:
  Sw: {type: netgear, address: a}
things:
  XT5i: {controller: Sw, channel: 1, aliases: [Bench-XT]}
`))
	thing, ok := cfg.Things["xt5i"]
	if !ok || thing.Name != "xt5i" || thing.Controller != "sw" || !reflect.DeepEqual(thing.Aliases, []string{"bench-xt"}) {
		t.Fatalf("not lowercased: %+v", cfg.Things)
	}
	if _, ok := cfg.Controllers["sw"]; !ok {
		t.Fatalf("controller not lowercased")
	}

	_, err := ParseConfig([]byte(`
version: 1
controllers:
  sw: {type: netgear, address: a}
things:
  Lamp: {controller: sw, channel: 1}
  lamp: {controller: sw, channel: 2}
`))
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("want duplicate error, got %v", err)
	}
}

func TestParseConfigRejects(t *testing.T) {
	const base = "version: 1\ncontrollers:\n  sw: {type: netgear, address: a}\n"
	cases := []struct{ name, yaml, want string }{
		{"unknown key", base + "colour: {}\n", "colour"},
		{"version", "version: 2\n", "version"},
		{"missing version", "things: {}\n", "version"},
		{"controller password", "version: 1\ncontrollers:\n  sw: {type: netgear, address: a, password: x}\n", "literal credentials"},
		{"inline username", "version: 1\nthings:\n  l: {type: kauf, address: a, username: x}\n", "literal credentials"},
		{"groups", base + "groups: {a: [b]}\n", "groups file"},
		{"both", base + "things:\n  t: {controller: sw, type: kauf, address: a}\n", "both"},
		{"neither", base + "things:\n  t: {channel: 1}\n", "controller"},
		{"controller no address", "version: 1\ncontrollers:\n  sw: {type: netgear}\n", "address"},
		{"inline no address", "version: 1\nthings:\n  t: {type: kauf}\n", "address"},
		{"thing protect", base + "things:\n  t: {controller: sw, protect: sometimes}\n", "protect"},
		{"default protect", "version: 1\ndefaults: {protect: sometimes}\n", "protect"},
		{"color rgb kelvin", base + "colors:\n  c: {rgb: \"#fff000\", kelvin: 3000}\n", "exactly one"},
		{"color none", base + "colors:\n  c: {}\n", "exactly one"},
		{"inline equals controller", base + "things:\n  sw: {type: kauf, address: a}\n", "controller name"},
		{"bad name", base + "things:\n  -bad: {controller: sw}\n", "invalid name"},
		{"bad alias", base + "things:\n  t: {controller: sw, aliases: [\"Bad Alias\"]}\n", "invalid name"},
		{"channel list", base + "things:\n  t: {controller: sw, channel: [1,2]}\n", "channel"},
		{"bad timeout", "version: 1\ndefaults: {timeout: soon}\n", "timeout"},
		{"bad controller timeout", "version: 1\ncontrollers:\n  sw: {type: netgear, address: a, timeout: soon}\n", "timeout"},
		{"zero controller timeout", "version: 1\ncontrollers:\n  sw: {type: netgear, address: a, timeout: 0s}\n", "timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseConfig([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestParseConfigControllerAddress(t *testing.T) {
	configWith := func(address string) string {
		return fmt.Sprintf("version: 1\ncontrollers:\n  sw: {type: netgear, address: %q}\nthings:\n  l: {type: kauf, address: %q}\n", address, "lamp.lab")
	}
	for _, address := range []string{"a", "switch.lab", "my_host", "192.168.1.10", "192.168.1.10:8080", "lamp.lab:80", "fe80::1", "fe80::1%eth0", "[fe80::1]:80"} {
		if _, err := ParseConfig([]byte(configWith(address))); err != nil {
			t.Errorf("address %q rejected: %v", address, err)
		}
	}
	for _, address := range []string{
		"http://192.168.1.10", "192.168.1.10/", "192.168.1.10/cm", "192.168.1.10?x=1", "192.168.1.10#top",
		"admin@192.168.1.10", "admin:secret@192.168.1.10", "192.168.1.10:", "192.168.1.10:http", "192.168.1.10:70000",
		"[fe80::1]", "[fe80::1]:", "[switch.lab]:80", "fe80::1]:80", "has space", ":80",
	} {
		_, err := ParseConfig([]byte(configWith(address)))
		if err == nil || !strings.Contains(err.Error(), `"sw"`) || !strings.Contains(err.Error(), "address") {
			t.Errorf("address %q: error = %v, want a config error naming controller sw and the address", address, err)
		}
	}
	inline := "version: 1\nthings:\n  lamp: {type: kauf, address: \"http://lamp.lab\"}\n"
	if _, err := ParseConfig([]byte(inline)); err == nil || !strings.Contains(err.Error(), `"lamp"`) {
		t.Errorf("inline scheme address error = %v, want one naming lamp", err)
	}
}

func TestParseConfigControllerTimeout(t *testing.T) {
	cfg := mustParse(t, []byte("version: 1\ncontrollers:\n  slow: {type: netgear, address: a, timeout: 20s}\n  fast: {type: netgear, address: b}\n"))
	if got := cfg.Controllers["slow"].Timeout; got != 20*time.Second {
		t.Errorf("slow timeout = %s, want 20s", got)
	}
	if got := cfg.Controllers["fast"].Timeout; got != 0 {
		t.Errorf("fast timeout = %s, want 0 (use the default)", got)
	}
}
