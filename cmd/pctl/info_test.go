package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
)

// squeeze collapses runs of spaces so assertions do not depend on tabwriter widths.
func squeeze(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func requireSqueezedContains(t *testing.T, text string, wanted ...string) {
	t.Helper()
	squeezed := squeeze(text)
	for _, fragment := range wanted {
		if !strings.Contains(squeezed, fragment) {
			t.Errorf("output missing %q:\n%s", fragment, text)
		}
	}
}

func TestInfoCommands(t *testing.T) {
	t.Run("status of everything", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		brightness, kelvin, power := 50, 2700, 3.2
		recorder.SetState("desk-lamp", "0", powerctl.State{On: true, Brightness: &brightness, Kelvin: &kelvin, PowerW: &power})
		stdout, _, code := runForTest(t, env, "status")
		requireEqual(t, code, 0)
		requireEqual(t, len(strings.Split(strings.TrimSpace(stdout), "\n")), 9)
		requireSqueezedContains(t, stdout, "desk-lamp on 50% 2700K 3.2W fake@192.168.1.60/0")
	})

	t.Run("status of targets", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "status", "lab-players", "dgx2")
		requireEqual(t, code, 0)
		requireEqual(t, len(strings.Split(strings.TrimSpace(stdout), "\n")), 4)
	})

	t.Run("status unknown target", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		_, stderr, code := runForTest(t, env, "status", "dgx3")
		requireEqual(t, code, 1)
		requireContains(t, stderr, "unknown target", "dgx2")
	})

	t.Run("status failed read exits 2 and survives quiet", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		recorder.Fail("tswitch1", "3", errBoom)
		stdout, _, code := runForTest(t, env, "-q", "status", "hd225")
		requireEqual(t, code, 2)
		requireContains(t, stdout, "hd225", "boom")
	})

	t.Run("status json", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-o", "json", "status", "xt5i")
		requireEqual(t, code, 0)
		var report jsonReport
		if err := json.Unmarshal([]byte(stdout), &report); err != nil {
			t.Fatal(err)
		}
		requireEqual(t, len(report.Results), 1)
	})

	t.Run("list", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "list")
		requireEqual(t, code, 0)
		requireSqueezedContains(t, stdout, "NAME ALIASES LOCATION CAPABILITIES PROTECT", "xt5i xt5,bench-xt tswitch1:2 power,cycle never",
			"GROUP MEMBERS ACTIONS", "bench bench-strip,desk-lamp,hd225,ls445,xt5i reboot-players,shutdown,startup", "lab-players hd225,ls445,xt5i -")
	})

	t.Run("list without groups has no groups section", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "version: 1\ngroups: {}\n")
		stdout, _, code := runForTest(t, env, "list")
		requireEqual(t, code, 0)
		if strings.Contains(stdout, "GROUP") {
			t.Errorf("groups section printed with no groups:\n%s", stdout)
		}
	})

	t.Run("list json", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-o", "json", "list")
		requireEqual(t, code, 0)
		var listing struct {
			Things []map[string]any
			Groups []struct {
				Name    string
				Members []string
				Actions []string
			}
		}
		if err := json.Unmarshal([]byte(stdout), &listing); err != nil {
			t.Fatal(err)
		}
		requireEqual(t, len(listing.Groups), 3)
		requireEqual(t, listing.Groups[0].Name, "ai-rack")
		requireEqual(t, len(listing.Groups[1].Actions), 3)
		things := listing.Things
		requireEqual(t, len(things), 9)
		for _, thing := range things {
			if thing["name"] == "xt5i" {
				requireEqual(t, thing["description"], "BrightSign XT5 on the bench")
				requireEqual(t, len(thing["aliases"].([]any)), 2)
				requireEqual(t, len(thing["capabilities"].([]any)), 2)
				return
			}
		}
		t.Fatal("xt5i missing")
	})

	t.Run("groups", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "groups")
		requireEqual(t, code, 0)
		requireSqueezedContains(t, stdout, "bench bench-strip,desk-lamp,hd225,ls445,xt5i reboot-players,shutdown,startup")
	})

	t.Run("groups json", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, _ := runForTest(t, env, "-o", "json", "groups")
		var groups []struct {
			Name    string
			Members []string
			Actions []string
		}
		if err := json.Unmarshal([]byte(stdout), &groups); err != nil {
			t.Fatal(err)
		}
		requireEqual(t, len(groups), 3)
	})

	t.Run("groups without a groups file prints nothing", func(t *testing.T) {
		env, _ := fakeEnvironment(t, strings.Replace(readFixture(t, sharedConfigFixture), "groups_file: fake-groups.yaml", "", 1), "")
		getenv := env.Getenv
		env.Getenv = func(name string) string {
			if name == "PCTL_GROUPS" {
				return ""
			}
			return getenv(name)
		}
		stdout, _, code := runForTest(t, env, "groups")
		requireEqual(t, code, 0)
		requireEqual(t, stdout, "")
	})

	t.Run("group detail", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "groups", "bench")
		requireEqual(t, code, 0)
		requireSqueezedContains(t, stdout, "Everything on the BrightSign test bench", "startup:", "1 bench-strip on stop-on-error", "2 lab-players on delay 2s", "3 desk-lamp 30% warm", "3 bench-strip off delay 5s")
	})

	t.Run("group detail json", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, _ := runForTest(t, env, "-o", "json", "groups", "ai-rack")
		var group struct {
			Name    string
			Members []string
			Actions []struct {
				Name  string
				Steps []struct {
					Step  int
					Delay string
				}
			}
		}
		if err := json.Unmarshal([]byte(stdout), &group); err != nil {
			t.Fatal(err)
		}
		requireEqual(t, group.Name, "ai-rack")
		requireEqual(t, len(group.Actions), 2)
		requireEqual(t, group.Actions[0].Name, "down")
		requireEqual(t, group.Actions[0].Steps[1].Delay, "1m0s")
		requireEqual(t, group.Actions[0].Steps[1].Step, 2)
	})

	t.Run("unknown group", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		_, stderr, code := runForTest(t, env, "groups", "bnch")
		requireEqual(t, code, 1)
		requireContains(t, stderr, "unknown group", "bench")
	})

	t.Run("colors and levels", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "colors")
		requireEqual(t, code, 0)
		requireSqueezedContains(t, stdout, "warm 2700K", "red #ff0000")
		stdout, _, code = runForTest(t, env, "-q", "levels")
		requireEqual(t, code, 0)
		requireSqueezedContains(t, stdout, "half 50%")
		stdout, _, _ = runForTest(t, env, "-o", "json", "levels")
		requireContains(t, stdout, `"percent": 50`)
		stdout, _, _ = runForTest(t, env, "-o", "json", "colors")
		requireContains(t, stdout, `"value": "2700K"`)
	})

	t.Run("config validate ok with warning", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		lookup := env.LookupEnv
		env.LookupEnv = func(name string) (string, bool) {
			if name == "PCTL_TEST_UNSET" {
				return "", false
			}
			return lookup(name)
		}
		stdout, stderr, code := runForTest(t, env, "config", "validate")
		requireEqual(t, code, 0)
		requireEqual(t, stdout, "ok\n")
		requireContains(t, stderr, "warning: environment variable PCTL_TEST_UNSET named in config is unset or empty")
	})

	t.Run("config validate json", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "-o", "json", "config", "validate")
		requireEqual(t, code, 0)
		requireContains(t, stdout, `"ok": true`, `"warnings": []`, `"errors": []`)
	})

	t.Run("config validate bad step", func(t *testing.T) {
		groups := strings.Replace(readFixture(t, sharedGroupsFixture), "action: on, stop_on_error: true", "action: explode, stop_on_error: true", 1)
		env, _ := fakeEnvironment(t, "", groups)
		stdout, stderr, code := runForTest(t, env, "config", "validate")
		requireEqual(t, code, 1)
		requireEqual(t, stdout, "")
		requireContains(t, stderr, "pctl: ", "explode")
	})
}
