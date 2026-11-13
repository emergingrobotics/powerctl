package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/all"
)

type deviceLog struct {
	mutex    sync.Mutex
	requests []string
}

func (l *deviceLog) all() []string {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return append([]string(nil), l.requests...)
}

// lightingDevice records every request and answers each one with state.
func lightingDevice(t *testing.T, state string) (*deviceLog, string) {
	t.Helper()
	log := &deviceLog{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The bulb is discovered through /events, which is not a light command.
		if r.URL.Path == "/events" {
			_, _ = w.Write([]byte("event: state\ndata: {\"id\":\"light-kauf_bulb\"}\n\n"))
			return
		}
		log.mutex.Lock()
		log.requests = append(log.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		log.mutex.Unlock()
		_, _ = w.Write([]byte(state))
	}))
	t.Cleanup(server.Close)
	return log, strings.TrimPrefix(server.URL, "http://")
}

// lightingEnvironment uses the real driver registry. The groups file that
// fakeEnvironment writes is hidden because this config has no groups.
func lightingEnvironment(t *testing.T, kaufAddress, tasmotaAddress string) Environment {
	t.Helper()
	configYAML := fmt.Sprintf(`version: 1
controllers:
  desk:
    type: kauf
    address: %s
  shelf:
    type: tasmota
    address: %s
    capabilities: [power, ct]
things:
  desk-lamp:
    controller: desk
    default_on:
      level: half
      color: warm
  shelf-light:
    controller: shelf
colors:
  red: { rgb: "#ff0000" }
  warm: { kelvin: 2700 }
  daylight: { kelvin: 6500 }
levels:
  half: 50
`, kaufAddress, tasmotaAddress)
	env, _ := fakeEnvironment(t, configYAML, "unused: true\n")
	env.Registry = all.Registry()
	configPath := env.Getenv("PCTL_CONFIG")
	env.Getenv = func(name string) string {
		if name == "PCTL_CONFIG" {
			return configPath
		}
		return ""
	}
	env.LookupEnv = func(name string) (string, bool) { return "", false }
	return env
}

func TestLightingEndToEnd(t *testing.T) {
	const kaufState = `{"state":"ON","brightness":128,"color_mode":"color_temp","color_temp":370}`
	const unreachable = "127.0.0.1:1"

	t.Run("desk-lamp level and color", func(t *testing.T) {
		kaufLog, kaufAddress := lightingDevice(t, kaufState)
		env := lightingEnvironment(t, kaufAddress, unreachable)
		stdout, stderr, code := runForTest(t, env, "desk-lamp", "30%", "warm")
		if code != 0 {
			t.Fatalf("code = %d stdout = %q stderr = %q", code, stdout, stderr)
		}
		requireEqual(t, strings.Join(kaufLog.all(), "\n"), strings.Join([]string{
			"POST /light/kauf_bulb/turn_on?brightness=77",
			"POST /light/kauf_bulb/turn_on?color_temp=370",
		}, "\n"))
	})

	t.Run("desk-lamp default_on", func(t *testing.T) {
		kaufLog, kaufAddress := lightingDevice(t, kaufState)
		env := lightingEnvironment(t, kaufAddress, unreachable)
		stdout, stderr, code := runForTest(t, env, "desk-lamp", "on")
		if code != 0 {
			t.Fatalf("code = %d stdout = %q stderr = %q", code, stdout, stderr)
		}
		requireEqual(t, strings.Join(kaufLog.all(), "\n"), strings.Join([]string{
			"POST /light/kauf_bulb/turn_on?brightness=128",
			"POST /light/kauf_bulb/turn_on?color_temp=370",
		}, "\n"))
	})

	t.Run("desk-lamp relative level", func(t *testing.T) {
		kaufLog, kaufAddress := lightingDevice(t, kaufState)
		env := lightingEnvironment(t, kaufAddress, unreachable)
		stdout, stderr, code := runForTest(t, env, "desk-lamp", "+10")
		if code != 0 {
			t.Fatalf("code = %d stdout = %q stderr = %q", code, stdout, stderr)
		}
		requireEqual(t, strings.Join(kaufLog.all(), "\n"), strings.Join([]string{
			"GET /light/kauf_bulb?",
			"POST /light/kauf_bulb/turn_on?brightness=153",
		}, "\n"))
	})

	t.Run("shelf-light rejects a color it cannot show", func(t *testing.T) {
		tasmotaLog, tasmotaAddress := lightingDevice(t, `{"POWER":"ON"}`)
		env := lightingEnvironment(t, unreachable, tasmotaAddress)
		_, stderr, code := runForTest(t, env, "shelf-light", "red")
		requireEqual(t, code, ExitUsage)
		if got := tasmotaLog.all(); len(got) != 0 {
			t.Errorf("device saw %v, want no requests (stderr %q)", got, stderr)
		}
	})

	t.Run("shelf-light daylight", func(t *testing.T) {
		tasmotaLog, tasmotaAddress := lightingDevice(t, `{"POWER":"ON","Dimmer":100,"CT":154}`)
		env := lightingEnvironment(t, unreachable, tasmotaAddress)
		stdout, stderr, code := runForTest(t, env, "shelf-light", "daylight")
		if code != 0 {
			t.Fatalf("code = %d stdout = %q stderr = %q", code, stdout, stderr)
		}
		requests := tasmotaLog.all()
		if len(requests) != 1 || !strings.Contains(requests[0], "cmnd=CT+154") {
			t.Errorf("requests = %v, want one CT 154 command", requests)
		}
	})
}
