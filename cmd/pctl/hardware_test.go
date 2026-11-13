//go:build hardware

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/all"
)

// Opt-in hardware test, built only with -tags hardware (make test-hardware).
// It drives real devices named by PCTL_HARDWARE_CONFIG (config path) and
// PCTL_HARDWARE_TARGETS (comma-separated thing names), using the real OS
// environment for credentials, the real registry and the real clock. It runs
// unattended with IsTerminal false, so every action passes --force: targets may
// be protected and nothing can answer a prompt. Each target's original power
// state is restored on cleanup.

const hardwareCycleOffTime = "2s"

func hardwareRun(t *testing.T, configPath string, args ...string) (string, int) {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	environment := Environment{
		Stdin:      strings.NewReader(""),
		Stdout:     &stdout,
		Stderr:     &stderr,
		Getenv:     os.Getenv,
		LookupEnv:  os.LookupEnv,
		IsTerminal: func() bool { return false },
		HomeDir:    home,
		Registry:   all.Registry(),
		Clock:      powerctl.RealClock{},
	}
	full := append([]string{"--config", configPath, "--force"}, args...)
	code := run(context.Background(), full, environment)
	if code != ExitOK {
		t.Errorf("pctl %s: exit %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), code, stdout.String(), stderr.String())
	}
	return stdout.String(), code
}

func TestHardware(t *testing.T) {
	configPath, configSet := os.LookupEnv("PCTL_HARDWARE_CONFIG")
	if !configSet {
		t.Skip("PCTL_HARDWARE_CONFIG is not set")
	}
	targetList, targetsSet := os.LookupEnv("PCTL_HARDWARE_TARGETS")
	if !targetsSet {
		t.Skip("PCTL_HARDWARE_TARGETS is not set")
	}

	for _, target := range strings.Split(targetList, ",") {
		target = strings.TrimSpace(target)
		t.Run(target, func(t *testing.T) {
			originalOutput, code := hardwareRun(t, configPath, "--output", "json", target, "status")
			if code != ExitOK {
				t.FailNow()
			}
			var report struct {
				Results []struct {
					State *struct {
						On bool `json:"on"`
					} `json:"state"`
				} `json:"results"`
			}
			if err := json.Unmarshal([]byte(originalOutput), &report); err != nil {
				t.Fatalf("decode status output: %v\n%s", err, originalOutput)
			}
			if len(report.Results) == 0 {
				t.Fatalf("status of %q returned no results", target)
			}
			anyOn := false
			for _, result := range report.Results {
				if result.State == nil {
					t.Fatalf("status of %q returned no state:\n%s", target, originalOutput)
				}
				anyOn = anyOn || result.State.On
			}

			// A group cannot be restored member by member through one command,
			// so the target is restored to off only when every member was off.
			t.Cleanup(func() {
				restore := "off"
				if anyOn {
					restore = "on"
				}
				hardwareRun(t, configPath, target, restore)
			})

			hardwareRun(t, configPath, target, "status")
			hardwareRun(t, configPath, target, "off")
			hardwareRun(t, configPath, target, "on")
			hardwareRun(t, configPath, target, "cycle", hardwareCycleOffTime)
		})
	}
}
