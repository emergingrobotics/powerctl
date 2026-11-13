package httpx_test

import (
	"net/url"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
)

func TestURLHost(t *testing.T) {
	for address, want := range map[string]string{
		"lamp.lab":           "lamp.lab",
		"lamp.lab:8080":      "lamp.lab:8080",
		"192.168.1.10":       "192.168.1.10",
		"192.168.1.10:8080":  "192.168.1.10:8080",
		"fe80::1":            "[fe80::1]",
		"fe80::1%eth0":       "[fe80::1%eth0]",
		"[fe80::1]:80":       "[fe80::1]:80",
		"::ffff:192.168.1.1": "[::ffff:192.168.1.1]",
	} {
		if got := httpx.URLHost(address); got != want {
			t.Errorf("URLHost(%q) = %q, want %q", address, got, want)
		}
	}
	built := url.URL{Scheme: "http", Host: httpx.URLHost("fe80::1"), Path: "/cm"}
	if got := built.String(); got != "http://[fe80::1]/cm" {
		t.Errorf("URL = %q", got)
	}
	if _, err := url.Parse(built.String()); err != nil {
		t.Errorf("built URL does not parse: %v", err)
	}
}
