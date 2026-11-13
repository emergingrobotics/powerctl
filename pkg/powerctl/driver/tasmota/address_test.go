package tasmota_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/tasmota"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx/httpxtest"
)

func TestTasmotaBracketsBareIPv6Address(t *testing.T) {
	for address, wantHost := range map[string]string{"fe80::1": "[fe80::1]", "[fe80::1]:8080": "[fe80::1]:8080", "lamp.lab": "lamp.lab"} {
		recorder := &httpxtest.HostRecorder{}
		controller := tasmota.New(address, tasmota.WithHTTPClient(&http.Client{Transport: recorder}))
		endpoint, err := controller.Endpoint("1")
		if err != nil {
			t.Fatal(err)
		}
		if err := endpoint.SetPower(context.Background(), true); err == nil {
			t.Fatalf("%s: SetPower succeeded with no device", address)
		}
		hosts := recorder.Hosts()
		if len(hosts) == 0 || hosts[0] != wantHost {
			t.Errorf("%s: request hosts = %v, want %q", address, hosts, wantHost)
		}
	}
}
