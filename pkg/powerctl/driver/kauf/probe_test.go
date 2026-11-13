package kauf_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/kauf"
)

// probeServer answers /events with the given status and body; a body that
// never ends is modelled by the held variant below.
func probeServer(t *testing.T, status int, body string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/events" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://")
}

const otherEsphomeEvents = "event: ping\ndata: {\"title\":\"Other\"}\n\nevent: state\ndata: {\"id\":\"light-other\"}\n\n"

func TestKaufProbe(t *testing.T) {
	var prober powerctl.Prober = kauf.Driver{}

	t.Run("recognized", func(t *testing.T) {
		address := probeServer(t, 200, realEvents)
		result, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err != nil {
			t.Fatal(err)
		}
		if result.Type != "kauf" {
			t.Fatalf("result = %+v", result)
		}
		for _, want := range []string{"type: kauf", "address: " + address, "kauf_bulb_59629d"} {
			if !strings.Contains(result.Snippet, want) {
				t.Errorf("snippet lacks %q:\n%s", want, result.Snippet)
			}
		}
		cfg, err := config.ParseConfig([]byte("version: 1\n" + result.Snippet))
		if err != nil {
			t.Fatalf("snippet is not valid config: %v\n%s", err, result.Snippet)
		}
		if _, found := cfg.Controllers["changeme"]; !found {
			t.Fatalf("no changeme controller:\n%s", result.Snippet)
		}
	})

	t.Run("old firmware recognized", func(t *testing.T) {
		address := probeServer(t, 200, oldFirmwareEvents)
		if _, err := prober.Probe(context.Background(), http.DefaultClient, address); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("endless stream without a kauf light returns within the attempt timeout", func(t *testing.T) {
		_, address := newEventsBulb(t, otherEsphomeEvents, true)
		attempt, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		started := time.Now()
		_, err := prober.Probe(attempt, http.DefaultClient, address)
		if !errors.Is(err, powerctl.ErrNotRecognized) {
			t.Fatalf("err = %v, want ErrNotRecognized", err)
		}
		if elapsed := time.Since(started); elapsed > 3*time.Second {
			t.Errorf("probe took %s", elapsed)
		}
	})

	t.Run("single-line page larger than the line cap is not recognized", func(t *testing.T) {
		address := probeServer(t, 200, "<html>"+strings.Repeat("x", 70<<10)+"</html>")
		if _, err := prober.Probe(context.Background(), http.DefaultClient, address); !errors.Is(err, powerctl.ErrNotRecognized) {
			t.Errorf("err = %v, want ErrNotRecognized", err)
		}
	})

	t.Run("not a kauf bulb", func(t *testing.T) {
		cases := map[string][2]any{
			"not found":    {404, ""},
			"html":         {200, "<html></html>"},
			"other entity": {200, otherEsphomeEvents},
			"no id":        {200, "data: {\"state\":\"ON\"}\n\n"},
			"unauthorized": {401, ""},
		}
		for label, response := range cases {
			address := probeServer(t, response[0].(int), response[1].(string))
			if _, err := prober.Probe(context.Background(), http.DefaultClient, address); !errors.Is(err, powerctl.ErrNotRecognized) {
				t.Errorf("%s: err = %v, want ErrNotRecognized", label, err)
			}
		}
	})

	t.Run("unreachable is a real error", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		address := strings.TrimPrefix(server.URL, "http://")
		server.Close()
		_, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err == nil || errors.Is(err, powerctl.ErrNotRecognized) {
			t.Fatalf("err = %v, want a transport error", err)
		}
	})
}
