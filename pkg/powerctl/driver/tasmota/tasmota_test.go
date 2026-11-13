package tasmota_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/tasmota"
)

type requestLog struct {
	mutex    sync.Mutex
	requests []string
}

func (l *requestLog) add(request *http.Request) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.requests = append(l.requests, request.URL.RequestURI())
}

func (l *requestLog) all() []string {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return append([]string(nil), l.requests...)
}

// fakeDevice answers /cm by looking the decoded cmnd up in responses.
func fakeDevice(t *testing.T, log *requestLog, responses map[string]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		body, found := responses[r.URL.Query().Get("cmnd")]
		if !found || r.URL.Path != "/cm" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func addressOf(server *httptest.Server) string {
	return strings.TrimPrefix(server.URL, "http://")
}

func lookupOf(values map[string]string) credentials.LookupFunc {
	return func(name string) (string, bool) {
		value, present := values[name]
		return value, present
	}
}

func endpointOf(t *testing.T, controller *tasmota.Controller, channel string) powerctl.Endpoint {
	t.Helper()
	endpoint, err := controller.Endpoint(channel)
	if err != nil {
		t.Fatalf("Endpoint(%q): %v", channel, err)
	}
	return endpoint
}

func TestTasmotaValidation(t *testing.T) {
	driver := tasmota.Driver{}
	if driver.Type() != "tasmota" {
		t.Fatalf("Type = %q", driver.Type())
	}
	base := config.ControllerSpec{Name: "lamp", Address: "10.0.0.9"}

	valid := map[string][]string{"empty": nil, "power": {"power"}}
	for label, capabilities := range valid {
		spec := base
		spec.Capabilities = capabilities
		if err := driver.ValidateController(spec); err != nil {
			t.Errorf("%s: %v", label, err)
		}
	}

	invalid := map[string]config.ControllerSpec{
		"no address":       {Name: "lamp"},
		"ct without power": {Name: "lamp", Address: "x", Capabilities: []string{"ct"}},
		"unknown":          {Name: "lamp", Address: "x", Capabilities: []string{"power", "sparkle"}},
		"generation":       {Name: "lamp", Address: "x", Generation: "2"},
		"url scheme":       {Name: "lamp", Address: "x", URLScheme: "name"},
	}
	for label, spec := range invalid {
		err := driver.ValidateController(spec)
		if err == nil || !strings.Contains(err.Error(), `"lamp"`) {
			t.Errorf("%s: want error naming the controller, got %v", label, err)
		}
	}
	spec := base
	spec.Capabilities = []string{"power", "brightness", "color", "ct"}
	if err := driver.ValidateController(spec); err != nil {
		t.Errorf("bulb capabilities rejected: %v", err)
	}

	if channel, err := driver.NormalizeChannel(base, ""); err != nil || channel != "1" {
		t.Errorf("NormalizeChannel(\"\") = %q, %v", channel, err)
	}
	if channel, err := driver.NormalizeChannel(base, "3"); err != nil || channel != "3" {
		t.Errorf("NormalizeChannel(3) = %q, %v", channel, err)
	}
	for _, channel := range []string{"0", "-1", "a", "1.5"} {
		if _, err := driver.NormalizeChannel(base, channel); err == nil {
			t.Errorf("NormalizeChannel(%q): want error", channel)
		}
	}

	want := powerctl.NewCapabilitySet(powerctl.CapPower, powerctl.CapCycle)
	if got := driver.Capabilities(base, "1"); got != want {
		t.Errorf("Capabilities = %v, want %v", got.Names(), want.Names())
	}
}

func TestTasmotaOpenDoesNoIO(t *testing.T) {
	log := &requestLog{}
	server := fakeDevice(t, log, nil)
	spec := config.ControllerSpec{Name: "lamp", Address: addressOf(server)}
	controller, err := tasmota.Driver{}.Open(spec, powerctl.DriverEnv{
		Credentials: credentials.New("", "UNSET_PASSWORD", lookupOf(nil)),
		HTTPClient:  server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Endpoint("1"); err != nil {
		t.Fatal(err)
	}
	if len(log.all()) != 0 {
		t.Fatalf("Open made requests: %v", log.all())
	}
}

func TestTasmotaPower(t *testing.T) {
	ctx := context.Background()
	log := &requestLog{}
	server := fakeDevice(t, log, map[string]string{
		"Power1 On":  `{"POWER1":"ON"}`,
		"Power1 Off": `{"POWER1":"ON"}`,
	})
	endpoint := endpointOf(t, tasmota.New(addressOf(server), tasmota.WithHTTPClient(server.Client())), "1")
	if err := endpoint.SetPower(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := log.all(); len(got) != 1 || got[0] != "/cm?cmnd=Power1+On" {
		t.Fatalf("requests = %v", got)
	}
	if err := endpoint.SetPower(ctx, false); err == nil {
		t.Fatal("response ON after Off: want error")
	}
}

func TestTasmotaPowerKeyAcceptance(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		channel  string
		cmnd     string
		response string
		wantErr  bool
	}{
		{"channel 1 bare POWER", "1", "Power1 On", `{"POWER":"ON"}`, false},
		{"channel 1 POWER1", "1", "Power1 On", `{"POWER1":"ON"}`, false},
		{"case-insensitive value", "1", "Power1 On", `{"POWER1":"on"}`, false},
		{"channel 2 POWER2", "2", "Power2 On", `{"POWER2":"ON"}`, false},
		{"channel 2 bare POWER rejected", "2", "Power2 On", `{"POWER":"ON"}`, true},
		{"unknown command", "1", "Power1 On", `{"Command":"Unknown"}`, true},
		{"non-string value", "1", "Power1 On", `{"POWER1":1}`, true},
		{"unexpected value", "1", "Power1 On", `{"POWER1":"TOGGLE"}`, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := fakeDevice(t, &requestLog{}, map[string]string{testCase.cmnd: testCase.response})
			endpoint := endpointOf(t, tasmota.New(addressOf(server), tasmota.WithHTTPClient(server.Client())), testCase.channel)
			err := endpoint.SetPower(ctx, true)
			if (err != nil) != testCase.wantErr {
				t.Fatalf("err = %v, wantErr %t", err, testCase.wantErr)
			}
		})
	}
}

func TestTasmotaHTTPStatusIsError(t *testing.T) {
	server := fakeDevice(t, &requestLog{}, nil)
	endpoint := endpointOf(t, tasmota.New(addressOf(server), tasmota.WithHTTPClient(server.Client())), "1")
	err := endpoint.SetPower(context.Background(), true)
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v, want HTTP 404", err)
	}
}

func TestTasmotaState(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		channel   string
		power     string
		status    string
		wantOn    bool
		wantPower *float64
	}{
		{"metered", "1", `{"POWER1":"ON"}`, `{"StatusSNS":{"ENERGY":{"Power":7}}}`, true, ptr(7)},
		{"no energy block", "1", `{"POWER1":"OFF"}`, `{"StatusSNS":{"Time":"x"}}`, false, nil},
		{"per-channel array", "2", `{"POWER2":"ON"}`, `{"StatusSNS":{"ENERGY":{"Power":[3.5,12]}}}`, true, ptr(12)},
		{"array shorter than channel", "2", `{"POWER2":"ON"}`, `{"StatusSNS":{"ENERGY":{"Power":[3.5]}}}`, true, nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := fakeDevice(t, &requestLog{}, map[string]string{
				"Power" + testCase.channel: testCase.power,
				"Status 8":                 testCase.status,
			})
			endpoint := endpointOf(t, tasmota.New(addressOf(server), tasmota.WithHTTPClient(server.Client())), testCase.channel)
			state, err := endpoint.State(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if state.On != testCase.wantOn {
				t.Errorf("On = %t", state.On)
			}
			switch {
			case testCase.wantPower == nil && state.PowerW != nil:
				t.Errorf("PowerW = %v, want nil", *state.PowerW)
			case testCase.wantPower != nil && (state.PowerW == nil || *state.PowerW != *testCase.wantPower):
				t.Errorf("PowerW = %v, want %v", state.PowerW, *testCase.wantPower)
			}
		})
	}
}

func TestTasmotaStateMalformedEnergy(t *testing.T) {
	server := fakeDevice(t, &requestLog{}, map[string]string{
		"Power1":   `{"POWER1":"ON"}`,
		"Status 8": `{"StatusSNS":{"ENERGY":{"Power":"high"}}}`,
	})
	endpoint := endpointOf(t, tasmota.New(addressOf(server), tasmota.WithHTTPClient(server.Client())), "1")
	if _, err := endpoint.State(context.Background()); err == nil {
		t.Fatal("string power: want error")
	}
}

func ptr(value float64) *float64 { return &value }

func TestTasmotaCredentials(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name       string
		credential credentials.Credentials
		wantUser   string
		wantErr    string
	}{
		{"default admin", credentials.New("", "TAS_PASS", lookupOf(map[string]string{"TAS_PASS": "s3 cret&"})), "admin", ""},
		{"username override", credentials.New("TAS_USER", "TAS_PASS", lookupOf(map[string]string{"TAS_USER": "greg", "TAS_PASS": "s3 cret&"})), "greg", ""},
		{"unset password", credentials.New("", "TAS_MISSING", lookupOf(nil)), "", "TAS_MISSING"},
		{"username without password", credentials.New("TAS_USER", "", lookupOf(map[string]string{"TAS_USER": "greg"})), "", "password_env"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			log := &requestLog{}
			server := fakeDevice(t, log, map[string]string{"Power1 On": `{"POWER1":"ON"}`})
			endpoint := endpointOf(t, tasmota.New(addressOf(server),
				tasmota.WithHTTPClient(server.Client()), tasmota.WithCredentials(testCase.credential)), "1")
			err := endpoint.SetPower(ctx, true)
			if testCase.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, testCase.wantErr)
				}
				if len(log.all()) != 0 {
					t.Fatalf("request sent despite credential error: %v", log.all())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := url.Parse(log.all()[0])
			if err != nil {
				t.Fatal(err)
			}
			query := parsed.Query()
			if query.Get("user") != testCase.wantUser || query.Get("password") != "s3 cret&" || query.Get("cmnd") != "Power1 On" {
				t.Fatalf("query = %v", query)
			}
		})
	}
}

func TestTasmotaNoCredentialsSendsNoAuthParameters(t *testing.T) {
	log := &requestLog{}
	server := fakeDevice(t, log, map[string]string{"Power1 On": `{"POWER1":"ON"}`})
	endpoint := endpointOf(t, tasmota.New(addressOf(server), tasmota.WithHTTPClient(server.Client())), "1")
	if err := endpoint.SetPower(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if got := log.all()[0]; strings.Contains(got, "user") || strings.Contains(got, "password") {
		t.Fatalf("request = %q", got)
	}
}

// The password travels in the query string, and net/http errors embed the full
// URL, so the driver must not let it reach an error message.
func TestTasmotaTransportErrorDoesNotLeakPassword(t *testing.T) {
	server := fakeDevice(t, &requestLog{}, nil)
	address := addressOf(server)
	server.Close()
	endpoint := endpointOf(t, tasmota.New(address,
		tasmota.WithCredentials(credentials.New("", "TAS_PASS", lookupOf(map[string]string{"TAS_PASS": "topsecret"})))), "1")
	err := endpoint.SetPower(context.Background(), true)
	if err == nil {
		t.Fatal("want connection error")
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("error leaks password: %v", err)
	}
}

// A malformed address fails while building the request, and that error embeds
// the full URL including the query-string password.
func TestTasmotaRequestBuildErrorDoesNotLeakPassword(t *testing.T) {
	endpoint := endpointOf(t, tasmota.New("bad host\x7f",
		tasmota.WithCredentials(credentials.New("", "TAS_PASS", lookupOf(map[string]string{"TAS_PASS": "topsecret"})))), "1")
	err := endpoint.SetPower(context.Background(), true)
	if err == nil {
		t.Fatal("want request build error")
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("error leaks password: %v", err)
	}
}

func TestTasmotaCheck(t *testing.T) {
	ctx := context.Background()
	log := &requestLog{}
	server := fakeDevice(t, log, map[string]string{
		"Power1": `{"POWER1":"ON"}`,
		"Power2": `{"POWER2":"OFF"}`,
		"Power3": `{"Command":"Unknown"}`,
	})
	controller := tasmota.New(addressOf(server), tasmota.WithHTTPClient(server.Client()))
	if err := controller.Check(ctx, []string{"1", "2"}); err != nil {
		t.Fatal(err)
	}
	if got := log.all(); len(got) != 2 {
		t.Errorf("requests = %v", got)
	}
	err := controller.Check(ctx, []string{"2", "3"})
	if err == nil || !strings.Contains(err.Error(), "channel 3") {
		t.Errorf("error = %v", err)
	}

	single := fakeDevice(t, &requestLog{}, map[string]string{"Power1": `{"POWER":"OFF"}`})
	if err := tasmota.New(addressOf(single), tasmota.WithHTTPClient(single.Client())).Check(ctx, []string{"1"}); err != nil {
		t.Errorf("bare POWER key: %v", err)
	}
	if err := controller.Check(ctx, []string{"0"}); err == nil {
		t.Error("channel 0 accepted")
	}
}
