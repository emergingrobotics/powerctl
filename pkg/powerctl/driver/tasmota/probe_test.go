package tasmota_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/tasmota"
)

func probeServer(t *testing.T, status int, body string) (address string, queries *[]string) {
	t.Helper()
	seen := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cm" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		seen = append(seen, r.URL.Query().Get("cmnd"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://"), &seen
}

func snippetLines(snippet string) []string {
	lines := strings.Split(snippet, "\n")
	for index := range lines {
		lines[index] = strings.TrimSpace(lines[index])
	}
	return lines
}

func hasLine(snippet, want string) bool {
	for _, line := range snippetLines(snippet) {
		if line == want {
			return true
		}
	}
	return false
}

func requireValidSnippet(t *testing.T, snippet string) {
	t.Helper()
	cfg, err := config.ParseConfig([]byte("version: 1\n" + snippet))
	if err != nil {
		t.Fatalf("snippet is not valid config: %v\n%s", err, snippet)
	}
	if _, found := cfg.Controllers["changeme"]; !found {
		t.Fatalf("no changeme controller:\n%s", snippet)
	}
}

func TestTasmotaProbe(t *testing.T) {
	var prober powerctl.Prober = tasmota.Driver{}

	t.Run("bulb capabilities from StatusSTS", func(t *testing.T) {
		address, queries := probeServer(t, 200, `{"Status":{"DeviceName":"Lamp"},"StatusSTS":{"POWER":"ON","Dimmer":40,"CT":300}}`)
		result, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err != nil {
			t.Fatal(err)
		}
		if got := *queries; len(got) != 1 || got[0] != "Status 0" {
			t.Errorf("queries = %q", got)
		}
		if result.Type != "tasmota" || result.Model != "Lamp" {
			t.Fatalf("result = %+v", result)
		}
		for _, want := range []string{"type: tasmota", "address: " + address, "capabilities: [power, brightness, ct]"} {
			if !hasLine(result.Snippet, want) {
				t.Errorf("snippet lacks %q:\n%s", want, result.Snippet)
			}
		}
		requireValidSnippet(t, result.Snippet)
	})

	t.Run("color needs six hex digits", func(t *testing.T) {
		address, _ := probeServer(t, 200, `{"StatusSTS":{"POWER":"OFF","Dimmer":10,"Color":"FF8000"}}`)
		result, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err != nil {
			t.Fatal(err)
		}
		if !hasLine(result.Snippet, "capabilities: [power, brightness, color]") {
			t.Errorf("snippet:\n%s", result.Snippet)
		}
		requireValidSnippet(t, result.Snippet)

		short, _ := probeServer(t, 200, `{"StatusSTS":{"POWER":"OFF","Color":"FF"}}`)
		result, err = prober.Probe(context.Background(), http.DefaultClient, short)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(result.Snippet, "capabilities") {
			t.Errorf("short Color must not declare color:\n%s", result.Snippet)
		}
	})

	t.Run("plain relay omits capabilities", func(t *testing.T) {
		address, _ := probeServer(t, 200, `{"StatusSTS":{"POWER1":"ON","POWER2":"OFF"}}`)
		result, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(result.Snippet, "capabilities") || strings.Contains(result.Snippet, "password_env") {
			t.Errorf("snippet:\n%s", result.Snippet)
		}
		requireValidSnippet(t, result.Snippet)
	})

	t.Run("401 means a web password", func(t *testing.T) {
		address, _ := probeServer(t, 401, "Unauthorized")
		result, err := prober.Probe(context.Background(), http.DefaultClient, address)
		if err != nil {
			t.Fatal(err)
		}
		if result.Type != "tasmota" || !hasLine(result.Snippet, "password_env: CHANGEME_PASSWORD") {
			t.Errorf("result = %+v", result)
		}
		requireValidSnippet(t, result.Snippet)
	})

	t.Run("not a tasmota", func(t *testing.T) {
		cases := map[string][2]any{
			"not found":  {404, ""},
			"html":       {200, "<html></html>"},
			"other json": {200, `{"hello":1}`},
			"no sts":     {200, `{"Status":{}}`},
		}
		for label, response := range cases {
			address, _ := probeServer(t, response[0].(int), response[1].(string))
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
