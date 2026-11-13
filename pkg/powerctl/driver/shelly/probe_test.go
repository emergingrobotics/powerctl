package shelly_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/shelly"
)

func probeServer(t *testing.T, status int, body string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/shelly" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return addressOf(server)
}

func requireValidSnippet(t *testing.T, snippet string) {
	t.Helper()
	cfg, err := config.ParseConfig([]byte("version: 1\n" + snippet))
	if err != nil {
		t.Fatalf("snippet is not valid config: %v\n%s", err, snippet)
	}
	if _, found := cfg.Controllers["changeme"]; !found {
		t.Fatalf("snippet has no changeme controller:\n%s", snippet)
	}
}

func TestShellyProbe(t *testing.T) {
	var prober powerctl.Prober = shelly.Driver{}

	t.Run("gen2", func(t *testing.T) {
		address := probeServer(t, 200, `{"gen":2,"model":"SNPL-00116US","auth_en":false}`)
		result, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err != nil {
			t.Fatal(err)
		}
		if result.Type != "shelly" || result.Model != "SNPL-00116US" {
			t.Fatalf("result = %+v", result)
		}
		for _, want := range []string{"type: shelly", "address: " + address, "generation: 2"} {
			if !containsLine(result.Snippet, want) {
				t.Errorf("snippet lacks %q:\n%s", want, result.Snippet)
			}
		}
		if containsLine(result.Snippet, "password_env: CHANGEME_PASSWORD") {
			t.Errorf("snippet has password_env without auth:\n%s", result.Snippet)
		}
		requireValidSnippet(t, result.Snippet)
	})

	t.Run("gen2 with auth", func(t *testing.T) {
		address := probeServer(t, 200, `{"gen":3,"model":"S3PM-001PCEU16","auth_en":true}`)
		result, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err != nil {
			t.Fatal(err)
		}
		if !containsLine(result.Snippet, "generation: 2") || !containsLine(result.Snippet, "password_env: CHANGEME_PASSWORD") {
			t.Errorf("snippet:\n%s", result.Snippet)
		}
		if containsLine(result.Snippet, "username_env: CHANGEME_USER") {
			t.Errorf("gen2 digest user is fixed, snippet:\n%s", result.Snippet)
		}
		requireValidSnippet(t, result.Snippet)
	})

	t.Run("gen1 with auth", func(t *testing.T) {
		address := probeServer(t, 200, `{"type":"SHSW-1","auth":true}`)
		result, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err != nil {
			t.Fatal(err)
		}
		if result.Model != "SHSW-1" || !containsLine(result.Snippet, "generation: 1") ||
			!containsLine(result.Snippet, "username_env: CHANGEME_USER") || !containsLine(result.Snippet, "password_env: CHANGEME_PASSWORD") {
			t.Errorf("result = %+v", result)
		}
		requireValidSnippet(t, result.Snippet)
	})

	t.Run("not a shelly", func(t *testing.T) {
		for label, server := range map[string][2]any{
			"not found":    {404, ""},
			"html":         {200, "<html></html>"},
			"other json":   {200, `{"hello":1}`},
			"unauthorized": {401, ""},
		} {
			address := probeServer(t, server[0].(int), server[1].(string))
			if _, err := prober.Probe(context.Background(), http.DefaultClient, address); !errors.Is(err, powerctl.ErrNotRecognized) {
				t.Errorf("%s: err = %v, want ErrNotRecognized", label, err)
			}
		}
	})

	t.Run("unreachable is a real error", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		address := addressOf(server)
		server.Close()
		_, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err == nil || errors.Is(err, powerctl.ErrNotRecognized) {
			t.Fatalf("err = %v, want a transport error", err)
		}
	})
}

func containsLine(text, want string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
