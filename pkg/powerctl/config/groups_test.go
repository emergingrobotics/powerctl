package config

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func mustParseGroups(t *testing.T, data []byte) map[string]Group {
	t.Helper()
	groups, err := ParseGroups(data)
	if err != nil {
		t.Fatalf("ParseGroups: %v", err)
	}
	return groups
}

func TestParseGroupsVisionExample(t *testing.T) {
	groups := mustParseGroups(t, readTestdata(t, "vision-groups.yaml"))
	if len(groups) != 3 {
		t.Fatalf("got %d groups", len(groups))
	}
	lab := groups["lab-players"]
	if lab.Name != "lab-players" || !reflect.DeepEqual(lab.Members, []string{"xt5i", "hd225", "ls445"}) || len(lab.Actions) != 0 {
		t.Fatalf("lab-players wrong: %+v", lab)
	}
	bench := groups["bench"]
	if bench.Description != "Everything on the BrightSign test bench" || len(bench.Members) != 3 || len(bench.Actions) != 3 {
		t.Fatalf("bench wrong: %+v", bench)
	}
	startup := bench.Actions["startup"]
	if startup.Name != "startup" || len(startup.Steps) != 3 {
		t.Fatalf("startup wrong: %+v", startup)
	}
	if startup.Steps[0] != (Step{Target: "bench-strip", Action: "on", StopOnError: true}) {
		t.Fatalf("step 0 wrong: %+v", startup.Steps[0])
	}
	if startup.Steps[1].Delay != 2*time.Second {
		t.Fatalf("step 1 delay = %v", startup.Steps[1].Delay)
	}
	if startup.Steps[2].Action != "30% warm" {
		t.Fatalf("step 2 action = %q", startup.Steps[2].Action)
	}
	if bench.Actions["reboot-players"].Steps[0].Action != "cycle 10s" {
		t.Fatalf("reboot-players wrong")
	}
	if groups["ai-rack"].Actions["down"].Steps[0].Action != "off" {
		t.Fatalf("YAML off must stay a string: %+v", groups["ai-rack"].Actions["down"])
	}
	if groups["ai-rack"].Actions["down"].Steps[1].Delay != 60*time.Second {
		t.Fatalf("down delay wrong")
	}
}

func TestParseGroupsLowercases(t *testing.T) {
	groups := mustParseGroups(t, []byte(`
version: 1
groups:
  Bench:
    members: [Desk-Lamp]
    actions:
      Start:
        - { target: Desk-Lamp, action: "ON" }
`))
	bench, ok := groups["bench"]
	if !ok || bench.Name != "bench" || bench.Members[0] != "desk-lamp" {
		t.Fatalf("not lowercased: %+v", groups)
	}
	step := bench.Actions["start"].Steps[0]
	if step.Target != "desk-lamp" || step.Action != "on" {
		t.Fatalf("step not lowercased: %+v", step)
	}
}

func TestParseGroupsEmptyFile(t *testing.T) {
	groups := mustParseGroups(t, []byte("version: 1\n"))
	if len(groups) != 0 {
		t.Fatalf("want no groups, got %v", groups)
	}
}

func TestParseGroupsRejects(t *testing.T) {
	cases := []struct{ name, yaml, want string }{
		{"missing version", "groups:\n  a: [b]\n", "version"},
		{"wrong version", "version: 2\n", "version"},
		{"unknown step key", "version: 1\ngroups:\n  a:\n    members: [b]\n    actions:\n      go:\n        - { target: b, action: on, wait: 1s }\n", "wait"},
		{"unknown group key", "version: 1\ngroups:\n  a:\n    members: [b]\n    colour: red\n", "colour"},
		{"step without target", "version: 1\ngroups:\n  a:\n    members: [b]\n    actions:\n      go:\n        - { action: on }\n", "target"},
		{"step without action", "version: 1\ngroups:\n  a:\n    members: [b]\n    actions:\n      go:\n        - { target: b }\n", "action"},
		{"controllers key", "version: 1\ncontrollers:\n  c: {type: shelly, address: x}\n", "controllers"},
		{"duplicate after lowercasing", "version: 1\ngroups:\n  Bench: [a]\n  bench: [b]\n", "duplicate"},
		{"bad delay", "version: 1\ngroups:\n  a:\n    members: [b]\n    actions:\n      go:\n        - { target: b, action: on, delay: soon }\n", "delay"},
		{"negative delay", "version: 1\ngroups:\n  a:\n    members: [b]\n    actions:\n      go:\n        - { target: b, action: on, delay: -1s }\n", "delay"},
		{"invalid group name", "version: 1\ngroups:\n  'bad name': [a]\n", "bad name"},
		{"group is a scalar", "version: 1\ngroups:\n  a: nope\n", "group"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ParseGroups([]byte(testCase.yaml))
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("want error containing %q, got %v", testCase.want, err)
			}
		})
	}
}
