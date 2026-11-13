package config

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func visionConfig(t *testing.T) *Config {
	t.Helper()
	cfg, err := ParseConfig(readTestdata(t, "vision.yaml"))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	cfg.Groups = mustParseGroups(t, readTestdata(t, "vision-groups.yaml"))
	return cfg
}

func TestValidateVisionExampleIsValid(t *testing.T) {
	cfg := visionConfig(t)
	if err := Validate(cfg); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	want := []string{"bench-strip", "desk-lamp", "hd225", "ls445", "xt5i"}
	if got := cfg.FlattenGroup("bench"); !reflect.DeepEqual(got, want) {
		t.Fatalf("FlattenGroup(bench) = %v, want %v", got, want)
	}
	if target, err := cfg.Resolve("XT5"); err != nil || target != (Target{Name: "xt5i", Kind: TargetThing}) {
		t.Fatalf("Resolve(XT5) = %+v, %v", target, err)
	}
	if target, err := cfg.Resolve("Bench"); err != nil || target.Kind != TargetGroup {
		t.Fatalf("Resolve(Bench) = %+v, %v", target, err)
	}
	if _, err := cfg.Resolve("nothing"); err == nil {
		t.Fatal("Resolve(nothing) should fail")
	}
	if !cfg.Contains("bench", "lab-players") || !cfg.Contains("bench", "xt5i") || !cfg.Contains("bench", "xt5") {
		t.Fatal("bench should contain lab-players, xt5i and its alias xt5")
	}
	if cfg.Contains("lab-players", "desk-lamp") {
		t.Fatal("lab-players must not contain desk-lamp")
	}
}

func TestValidateRejects(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(cfg *Config)
		want   []string
	}{
		{"unknown controller", func(cfg *Config) {
			thing := cfg.Things["hd225"]
			thing.Controller = "nowhere"
			cfg.Things["hd225"] = thing
		}, []string{"unknown controller"}},
		{"alias equals another thing", func(cfg *Config) {
			thing := cfg.Things["hd225"]
			thing.Aliases = []string{"ls445"}
			cfg.Things["hd225"] = thing
		}, []string{"already used"}},
		{"alias equals own thing", func(cfg *Config) {
			thing := cfg.Things["hd225"]
			thing.Aliases = []string{"hd225"}
			cfg.Things["hd225"] = thing
		}, []string{"already used"}},
		{"duplicate alias within one thing", func(cfg *Config) {
			thing := cfg.Things["hd225"]
			thing.Aliases = []string{"hd", "hd"}
			cfg.Things["hd225"] = thing
		}, []string{"already used"}},
		{"alias equals a group name", func(cfg *Config) {
			thing := cfg.Things["hd225"]
			thing.Aliases = []string{"bench"}
			cfg.Things["hd225"] = thing
		}, []string{"already used"}},
		{"group equals thing name", func(cfg *Config) {
			cfg.Groups["hd225"] = Group{Name: "hd225", Members: []string{"ls445"}}
		}, []string{"already used"}},
		{"thing named status", func(cfg *Config) {
			cfg.Things["status"] = cfg.Things["hd225"]
		}, []string{"reserved"}},
		{"alias is a reserved word", func(cfg *Config) {
			thing := cfg.Things["hd225"]
			thing.Aliases = []string{"list"}
			cfg.Things["hd225"] = thing
		}, []string{"reserved"}},
		{"group named help", func(cfg *Config) {
			cfg.Groups["help"] = Group{Name: "help", Members: []string{"ls445"}}
		}, []string{"reserved"}},
		{"group member unknown", func(cfg *Config) {
			cfg.Groups["lab-players"] = Group{Name: "lab-players", Members: []string{"ghost"}}
		}, []string{"unknown member"}},
		{"group member invalid name", func(cfg *Config) {
			cfg.Groups["lab-players"] = Group{Name: "lab-players", Members: []string{"Bad Name"}}
		}, []string{"invalid name"}},
		{"group cycle", func(cfg *Config) {
			cfg.Groups["a"] = Group{Name: "a", Members: []string{"b"}}
			cfg.Groups["b"] = Group{Name: "b", Members: []string{"a"}}
		}, []string{"cycle", "a -> b -> a"}},
		{"group contains itself", func(cfg *Config) {
			cfg.Groups["a"] = Group{Name: "a", Members: []string{"a"}}
		}, []string{"cycle"}},
		{"group action named off", func(cfg *Config) {
			addAction(cfg, "off", Step{Target: "hd225", Action: "on"})
		}, []string{"collides"}},
		{"group action named like a color", func(cfg *Config) {
			addAction(cfg, "warm", Step{Target: "hd225", Action: "on"})
		}, []string{"collides"}},
		{"group action named like a level", func(cfg *Config) {
			addAction(cfg, "half", Step{Target: "hd225", Action: "on"})
		}, []string{"collides"}},
		{"step target not in group", func(cfg *Config) {
			addAction(cfg, "go", Step{Target: "dgx2", Action: "on"})
		}, []string{"not a member"}},
		{"step target is another group action name", func(cfg *Config) {
			addAction(cfg, "go", Step{Target: "shutdown", Action: "on"})
		}, []string{"unknown"}},
		{"step target unknown", func(cfg *Config) {
			addAction(cfg, "go", Step{Target: "ghost", Action: "on"})
		}, []string{"unknown"}},
		{"step target invalid name", func(cfg *Config) {
			addAction(cfg, "go", Step{Target: "Bad Name", Action: "on"})
		}, []string{"invalid name"}},
		{"two problems at once", func(cfg *Config) {
			thing := cfg.Things["hd225"]
			thing.Controller = "nowhere"
			cfg.Things["hd225"] = thing
			cfg.Things["status"] = cfg.Things["ls445"]
		}, []string{"unknown controller", "reserved"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := visionConfig(t)
			testCase.mutate(cfg)
			err := Validate(cfg)
			if err == nil {
				t.Fatal("Validate returned nil")
			}
			for _, substring := range testCase.want {
				if !strings.Contains(err.Error(), substring) {
					t.Fatalf("error %q lacks %q", err, substring)
				}
			}
		})
	}
}

func addAction(cfg *Config, name string, steps ...Step) {
	bench := cfg.Groups["bench"]
	bench.Actions[name] = GroupAction{Name: name, Steps: steps}
	cfg.Groups["bench"] = bench
}

func TestFlattenGroupSurvivesCycle(t *testing.T) {
	cfg := visionConfig(t)
	cfg.Groups["a"] = Group{Name: "a", Members: []string{"b", "hd225"}}
	cfg.Groups["b"] = Group{Name: "b", Members: []string{"a", "ls445"}}
	want := []string{"hd225", "ls445"}
	if got := cfg.FlattenGroup("a"); !reflect.DeepEqual(got, want) {
		t.Fatalf("FlattenGroup(a) = %v, want %v", got, want)
	}
}

func TestValidateStepDelayUntouched(t *testing.T) {
	cfg := visionConfig(t)
	addAction(cfg, "go", Step{Target: "xt5", Action: "on", Delay: time.Second})
	if err := Validate(cfg); err != nil {
		t.Fatalf("alias step target in nested group should be valid: %v", err)
	}
}
