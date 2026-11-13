package httpx_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
)

func newCall(t *testing.T, server *httptest.Server, target any) httpx.Call {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return httpx.Call{Client: server.Client(), Request: request, Owner: "dev 1", Subject: "/x", Target: target}
}

func TestCallDecodesJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"a":3}`)) }))
	defer server.Close()
	var got struct{ A int }
	if err := newCall(t, server, &got).Do(); err != nil || got.A != 3 {
		t.Fatalf("Do = %v, %+v", err, got)
	}
}

func TestCallStatusError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	defer server.Close()
	err := newCall(t, server, nil).Do()
	var status *httpx.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusNotFound {
		t.Fatalf("err = %v, want StatusError 404", err)
	}
	if err.Error() != "dev 1: /x returned HTTP 404" {
		t.Errorf("message = %q", err)
	}
}

func TestCallNilTargetIgnoresBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("not json")) }))
	defer server.Close()
	if err := newCall(t, server, nil).Do(); err != nil {
		t.Fatalf("Do = %v", err)
	}
}

func TestCallDecodeErrorAndSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"a":"` + strings.Repeat("x", httpx.MaxResponseBytes) + `"}`))
	}))
	defer server.Close()
	var got map[string]string
	err := newCall(t, server, &got).Do()
	if err == nil || !strings.Contains(err.Error(), "dev 1: decode /x response") {
		t.Fatalf("err = %v, want size-limited decode failure", err)
	}
}

func TestCallSanitizesTransportError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	call := newCall(t, server, nil)
	server.Close()
	call.SanitizeTransportError = func(error) error { return errors.New("sanitized") }
	if err := call.Do(); err == nil || err.Error() != "sanitized" {
		t.Fatalf("err = %v, want sanitized", err)
	}
	call.SanitizeTransportError = nil
	if err := call.Do(); err == nil || !strings.HasPrefix(err.Error(), "dev 1: ") {
		t.Fatalf("err = %v, want owner prefix", err)
	}
}

func TestIsForeignResponse(t *testing.T) {
	statusServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer statusServer.Close()
	htmlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }))
	defer htmlServer.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	var target map[string]any
	if err := newCall(t, statusServer, &target).Do(); !httpx.IsForeignResponse(err) {
		t.Errorf("HTTP status: IsForeignResponse(%v) = false", err)
	}
	if err := newCall(t, htmlServer, &target).Do(); !httpx.IsForeignResponse(err) {
		t.Errorf("non-JSON body: IsForeignResponse(%v) = false", err)
	}
	if err := newCall(t, closed, &target).Do(); err == nil || httpx.IsForeignResponse(err) {
		t.Errorf("transport failure: IsForeignResponse(%v) = true", err)
	}
}
