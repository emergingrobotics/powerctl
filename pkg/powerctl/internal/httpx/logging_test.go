package httpx_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
)

func TestLoggingRedacts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	defer server.Close()

	var buffer bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buffer, nil))
	client := &http.Client{Transport: httpx.NewLoggingTransport(http.DefaultTransport, logger)}

	request, err := http.NewRequest(http.MethodGet, server.URL+"/cm?cmnd=Power1%20On&user=admin&password=s3cret", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Digest secretheader")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}

	logged := buffer.String()
	for _, want := range []string{"REDACTED", "cmnd=Power1", `"msg":"http request"`, `"level":"INFO"`, `"method":"GET"`, `"status":418`, `"duration"`} {
		if !strings.Contains(logged, want) {
			t.Errorf("log missing %q: %s", want, logged)
		}
	}
	for _, forbidden := range []string{"s3cret", "admin", "Authorization", "secretheader"} {
		if strings.Contains(logged, forbidden) {
			t.Errorf("log contains %q: %s", forbidden, logged)
		}
	}
}

func TestLoggingTransportErrorStillLogged(t *testing.T) {
	var buffer bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buffer, nil))
	client := &http.Client{Transport: httpx.NewLoggingTransport(http.DefaultTransport, logger)}
	if _, err := client.Get("http://127.0.0.1:1/x?password=s3cret"); err == nil {
		t.Fatal("expected connection error")
	}
	logged := buffer.String()
	if !strings.Contains(logged, "http request") || !strings.Contains(logged, `"error"`) {
		t.Errorf("failed request not logged with error: %s", logged)
	}
	if strings.Contains(logged, "s3cret") {
		t.Errorf("secret leaked: %s", logged)
	}
}
