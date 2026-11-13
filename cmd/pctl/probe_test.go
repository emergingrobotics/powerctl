package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/kauf"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/shelly"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/tasmota"
)

// probeEnvironment has no config file anywhere: probe must not need one.
func probeEnvironment(t *testing.T) Environment {
	t.Helper()
	registry, err := powerctl.NewRegistry(kauf.Driver{}, tasmota.Driver{}, shelly.Driver{})
	if err != nil {
		t.Fatal(err)
	}
	environment, _ := fakeEnvironment(t, "", "")
	environment.Getenv = func(string) string { return "" }
	environment.Registry = registry
	return environment
}

func probeDevice(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://")
}

// answering serves body at path and 404 everywhere else.
const kaufEvents = "event: ping\ndata: {}\n\nevent: state\ndata: {\"id\":\"light-kauf_bulb_59629d\"}\n\n"

func answering(path, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == path {
			_, _ = w.Write([]byte(body))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestProbeCommand(t *testing.T) {
	t.Run("shelly wins and snippet parses", func(t *testing.T) {
		address := probeDevice(t, answering("/shelly", `{"gen":2,"model":"SNPL-00116US"}`))
		stdout, stderr, code := runForTest(t, probeEnvironment(t), "probe", address)
		requireEqual(t, code, 0)
		requireContains(t, stdout, "# detected: shelly SNPL-00116US", "type: shelly", "generation: 2")
		requireEqual(t, stderr, "")
		if _, err := config.ParseConfig([]byte("version: 1\n" + stdout)); err != nil {
			t.Fatalf("output is not valid config: %v\n%s", err, stdout)
		}
	})

	t.Run("falls through to tasmota and kauf", func(t *testing.T) {
		tasmotaAddress := probeDevice(t, answering("/cm", `{"StatusSTS":{"POWER":"ON"}}`))
		stdout, _, code := runForTest(t, probeEnvironment(t), "probe", tasmotaAddress)
		requireEqual(t, code, 0)
		requireContains(t, stdout, "type: tasmota")

		kaufAddress := probeDevice(t, answering("/events", kaufEvents))
		stdout, _, code = runForTest(t, probeEnvironment(t), "probe", kaufAddress)
		requireEqual(t, code, 0)
		requireContains(t, stdout, "type: kauf")
	})

	t.Run("probe order is shelly before tasmota before kauf", func(t *testing.T) {
		address := probeDevice(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/shelly":
				_, _ = w.Write([]byte(`{"type":"SHSW-1"}`))
			case "/cm":
				_, _ = w.Write([]byte(`{"StatusSTS":{"POWER":"ON"}}`))
			default:
				_, _ = w.Write([]byte(kaufEvents))
			}
		})
		stdout, _, code := runForTest(t, probeEnvironment(t), "probe", address)
		requireEqual(t, code, 0)
		requireContains(t, stdout, "type: shelly")
	})

	t.Run("a failing prober does not stop later ones", func(t *testing.T) {
		dropped := false
		address := probeDevice(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/shelly" && !dropped {
				dropped = true
				connection, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				if err := connection.Close(); err != nil {
					t.Error(err)
				}
				return
			}
			answering("/events", kaufEvents)(w, r)
		})
		stdout, _, code := runForTest(t, probeEnvironment(t), "probe", address)
		requireEqual(t, code, 0)
		requireContains(t, stdout, "type: kauf")
	})

	t.Run("nothing recognized", func(t *testing.T) {
		address := probeDevice(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
		stdout, stderr, code := runForTest(t, probeEnvironment(t), "probe", address)
		requireEqual(t, code, 2)
		requireEqual(t, stdout, "")
		requireEqual(t, stderr, "pctl: "+address+": device not recognized\n")
	})

	t.Run("unreachable says so, with every error only under -v", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		address := strings.TrimPrefix(server.URL, "http://")
		server.Close()
		_, plain, code := runForTest(t, probeEnvironment(t), "probe", address)
		requireEqual(t, code, 2)
		if !strings.HasPrefix(plain, "pctl: "+address+": unreachable: ") || strings.Count(plain, "\n") != 1 {
			t.Errorf("stderr = %q, want one unreachable line", plain)
		}
		requireContains(t, plain, "connection refused")
		if strings.Contains(plain, "not recognized") {
			t.Errorf("stderr = %q, want no not-recognized claim", plain)
		}
		_, verbose, code := runForTest(t, probeEnvironment(t), "-v", "probe", address)
		requireEqual(t, code, 2)
		requireContains(t, verbose, "unreachable", "shelly:", "tasmota:", "kauf:")
	})

	t.Run("not recognized lists transport errors only under -v", func(t *testing.T) {
		dropped := false
		address := probeDevice(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/shelly" && !dropped {
				dropped = true
				connection, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				if err := connection.Close(); err != nil {
					t.Error(err)
				}
				return
			}
			w.WriteHeader(http.StatusNotFound)
		})
		_, verbose, code := runForTest(t, probeEnvironment(t), "-v", "probe", address)
		requireEqual(t, code, 2)
		requireContains(t, verbose, "device not recognized", "shelly:")
	})

	t.Run("json", func(t *testing.T) {
		address := probeDevice(t, answering("/events", kaufEvents))
		stdout, _, code := runForTest(t, probeEnvironment(t), "-o", "json", "probe", address)
		requireEqual(t, code, 0)
		var result map[string]string
		if err := json.Unmarshal([]byte(stdout), &result); err != nil {
			t.Fatal(err)
		}
		requireEqual(t, result["type"], "kauf")
		requireEqual(t, result["address"], address)
		requireContains(t, result["snippet"], "type: kauf")
	})

	t.Run("usage", func(t *testing.T) {
		_, stderr, code := runForTest(t, probeEnvironment(t), "probe")
		requireEqual(t, code, 1)
		requireContains(t, stderr, "probe takes exactly one address")
	})
}
