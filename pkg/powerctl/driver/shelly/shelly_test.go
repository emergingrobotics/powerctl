package shelly_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/shelly"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx/httpxtest"
)

// requestLog records "path?query" for every request a fake device receives.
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

func (l *requestLog) count(prefix string) int {
	matching := 0
	for _, request := range l.all() {
		if strings.HasPrefix(request, prefix) {
			matching++
		}
	}
	return matching
}

func (l *requestLog) last() string {
	all := l.all()
	return all[len(all)-1]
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

func endpointOf(t *testing.T, controller *shelly.Controller, channel string) powerctl.Endpoint {
	t.Helper()
	endpoint, err := controller.Endpoint(channel)
	if err != nil {
		t.Fatalf("Endpoint(%q): %v", channel, err)
	}
	return endpoint
}

func TestShellyDriverValidation(t *testing.T) {
	driver := shelly.Driver{}
	if driver.Type() != "shelly" {
		t.Fatalf("Type = %q", driver.Type())
	}
	for _, generation := range []string{"", "auto", "1", "2"} {
		spec := config.ControllerSpec{Name: "plug", Address: "10.0.0.5", Generation: generation}
		if err := driver.ValidateController(spec); err != nil {
			t.Errorf("generation %q: %v", generation, err)
		}
	}
	invalid := map[string]config.ControllerSpec{
		"generation":   {Name: "plug", Address: "10.0.0.5", Generation: "3"},
		"capabilities": {Name: "plug", Address: "10.0.0.5", Capabilities: []string{"power"}},
		"url_scheme":   {Name: "plug", Address: "10.0.0.5", URLScheme: "name"},
		"address":      {Name: "plug"},
	}
	for label, spec := range invalid {
		err := driver.ValidateController(spec)
		if err == nil {
			t.Errorf("%s: want error", label)
		} else if !strings.Contains(err.Error(), "plug") {
			t.Errorf("%s: error %q does not name the controller", label, err)
		}
	}

	spec := config.ControllerSpec{Name: "plug", Address: "10.0.0.5"}
	if channel, err := driver.NormalizeChannel(spec, ""); err != nil || channel != "0" {
		t.Errorf("NormalizeChannel(\"\") = %q, %v", channel, err)
	}
	if channel, err := driver.NormalizeChannel(spec, "2"); err != nil || channel != "2" {
		t.Errorf("NormalizeChannel(2) = %q, %v", channel, err)
	}
	for _, channel := range []string{"-1", "a", "1.5"} {
		if _, err := driver.NormalizeChannel(spec, channel); err == nil {
			t.Errorf("NormalizeChannel(%q): want error", channel)
		}
	}
	want := powerctl.NewCapabilitySet(powerctl.CapPower, powerctl.CapCycle)
	if got := driver.Capabilities(spec, "0"); got != want {
		t.Errorf("Capabilities = %v, want %v", got.Names(), want.Names())
	}
}

func TestShellyDriverOpenDoesNoIO(t *testing.T) {
	log := &requestLog{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { log.add(r) }))
	defer server.Close()
	spec := config.ControllerSpec{Name: "plug", Address: addressOf(server)}
	controller, err := shelly.Driver{}.Open(spec, powerctl.DriverEnv{
		Credentials: credentials.New("", "UNSET_PASSWORD", lookupOf(nil)),
		HTTPClient:  server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Endpoint("0"); err != nil {
		t.Fatal(err)
	}
	if len(log.all()) != 0 {
		t.Fatalf("Open made requests: %v", log.all())
	}
}

func gen1Server(log *requestLog, authorizations *[]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		if authorizations != nil {
			user, password, _ := r.BasicAuth()
			*authorizations = append(*authorizations, user+":"+password)
		}
		switch r.URL.Path {
		case "/shelly":
			_, _ = w.Write([]byte(`{"type":"SHPLG-S"}`))
		case "/relay/0":
			if r.URL.Query().Get("turn") == "on" {
				_, _ = w.Write([]byte(`{"ison":true}`))
				return
			}
			_, _ = w.Write([]byte(`{"ison":false}`))
		case "/relay/1":
			_, _ = w.Write([]byte(`{"relay":true}`))
		case "/meter/0":
			_, _ = w.Write([]byte(`{"power":12.5}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestShellyGen1(t *testing.T) {
	log := &requestLog{}
	server := gen1Server(log, nil)
	defer server.Close()
	ctx := context.Background()
	controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()))
	endpoint := endpointOf(t, controller, "0")

	if err := endpoint.SetPower(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := log.last(); got != "/relay/0?turn=on" {
		t.Errorf("SetPower(true) hit %q", got)
	}
	if err := endpoint.SetPower(ctx, false); err != nil {
		t.Fatal(err)
	}

	state, err := endpoint.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.On || state.PowerW == nil || *state.PowerW != 12.5 {
		t.Errorf("State = %+v", state)
	}

	cycler := endpoint.(powerctl.Cycler)
	if err := cycler.Cycle(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got := log.last(); got != "/relay/0?turn=off&timer=5" {
		t.Errorf("Cycle(0) hit %q", got)
	}
	if err := cycler.Cycle(ctx, 2500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got := log.last(); got != "/relay/0?turn=off&timer=3" {
		t.Errorf("Cycle(2.5s) hit %q", got)
	}
	if count := log.count("/shelly"); count != 1 {
		t.Errorf("/shelly fetched %d times, want 1", count)
	}
}

func TestShellyGen1ShapeAndStatusErrors(t *testing.T) {
	log := &requestLog{}
	server := gen1Server(log, nil)
	defer server.Close()
	ctx := context.Background()
	controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()))

	// The device answers turn=off with ison:false, so asking for "on" on relay 0
	// is satisfied but a relay that omits ison must fail.
	if err := endpointOf(t, controller, "1").SetPower(ctx, true); err == nil {
		t.Error("missing ison: want error")
	}

	err := endpointOf(t, controller, "9").SetPower(ctx, true)
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), addressOf(server)) {
		t.Errorf("404 error = %v, want status and address", err)
	}

	mismatch := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/shelly" {
			_, _ = w.Write([]byte(`{"type":"SHPLG-S"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ison":false}`))
	}))
	defer mismatch.Close()
	stuck := shelly.New(addressOf(mismatch), shelly.WithHTTPClient(mismatch.Client()))
	if err := endpointOf(t, stuck, "0").SetPower(ctx, true); err == nil {
		t.Error("ison false after turn=on: want error")
	}
}

func TestShellyGen1MeterMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shelly":
			_, _ = w.Write([]byte(`{"type":"SHSW-1"}`))
		case "/relay/0":
			_, _ = w.Write([]byte(`{"ison":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()))
	state, err := endpointOf(t, controller, "0").State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !state.On || state.PowerW != nil {
		t.Errorf("State = %+v, want On with nil PowerW", state)
	}
}

func TestShellyGen1BasicAuth(t *testing.T) {
	ctx := context.Background()
	var authorizations []string
	server := gen1Server(&requestLog{}, &authorizations)
	defer server.Close()
	lookup := lookupOf(map[string]string{"SH_USER": "admin", "SH_PASS": "secret"})

	controller := shelly.New(addressOf(server),
		shelly.WithHTTPClient(server.Client()),
		shelly.WithCredentials(credentials.New("SH_USER", "SH_PASS", lookup)))
	if err := endpointOf(t, controller, "0").SetPower(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := authorizations[len(authorizations)-1]; got != "admin:secret" {
		t.Errorf("basic auth = %q", got)
	}

	passwordOnly := shelly.New(addressOf(server),
		shelly.WithHTTPClient(server.Client()),
		shelly.WithCredentials(credentials.New("", "SH_PASS", lookup)))
	err := endpointOf(t, passwordOnly, "0").SetPower(ctx, true)
	if err == nil || !strings.Contains(err.Error(), "username_env") {
		t.Errorf("password without username: error = %v", err)
	}

	unset := shelly.New(addressOf(server),
		shelly.WithHTTPClient(server.Client()),
		shelly.WithCredentials(credentials.New("SH_USER", "SH_MISSING", lookup)))
	err = endpointOf(t, unset, "0").SetPower(ctx, true)
	var unsetError credentials.UnsetError
	if !errors.As(err, &unsetError) || unsetError.Variable != "SH_MISSING" {
		t.Errorf("unset password: error = %v", err)
	}
}

func TestShellyGen2(t *testing.T) {
	ctx := context.Background()
	log := &requestLog{}
	device := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		switch r.URL.Path {
		case "/shelly":
			_, _ = w.Write([]byte(`{"gen":2}`))
		case "/rpc/Switch.Set":
			_, _ = w.Write([]byte(`{"was_on":true}`))
		case "/rpc/Switch.GetStatus":
			_, _ = w.Write([]byte(`{"output":true,"apower":3.1}`))
		default:
			http.NotFound(w, r)
		}
	})
	server := httptest.NewServer(httpxtest.DigestHandler("admin", "pw", "SHA-256", device))
	defer server.Close()
	lookup := lookupOf(map[string]string{"SH_PASS": "pw"})
	controller := shelly.New(addressOf(server),
		shelly.WithHTTPClient(server.Client()),
		shelly.WithCredentials(credentials.New("", "SH_PASS", lookup)))
	endpoint := endpointOf(t, controller, "0")

	if err := endpoint.SetPower(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got := log.last(); got != "/rpc/Switch.Set?id=0&on=false" {
		t.Errorf("SetPower(false) hit %q", got)
	}
	state, err := endpoint.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !state.On || state.PowerW == nil || *state.PowerW != 3.1 {
		t.Errorf("State = %+v", state)
	}
	if err := endpoint.(powerctl.Cycler).Cycle(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got := log.last(); got != "/rpc/Switch.Set?id=0&on=false&toggle_after=5" {
		t.Errorf("Cycle(0) hit %q", got)
	}
}

func TestShellyGen2WrongPassword(t *testing.T) {
	server := httptest.NewServer(httpxtest.DigestHandler("admin", "pw", "MD5", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"gen":2}`))
	})))
	defer server.Close()
	controller := shelly.New(addressOf(server),
		shelly.WithHTTPClient(server.Client()),
		shelly.WithCredentials(credentials.New("", "SH_PASS", lookupOf(map[string]string{"SH_PASS": "wrong"}))))
	err := endpointOf(t, controller, "0").SetPower(context.Background(), true)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("error = %v, want 401", err)
	}
}

func TestShellyGen2UnsetPassword(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"gen":2}`))
	}))
	defer server.Close()
	controller := shelly.New(addressOf(server),
		shelly.WithHTTPClient(server.Client()),
		shelly.WithCredentials(credentials.New("", "SH_MISSING", lookupOf(nil))))
	err := endpointOf(t, controller, "0").SetPower(context.Background(), true)
	var unsetError credentials.UnsetError
	if !errors.As(err, &unsetError) || unsetError.Variable != "SH_MISSING" {
		t.Errorf("error = %v", err)
	}
}

func TestShellyGen2ServerErrorAndShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shelly":
			_, _ = w.Write([]byte(`{"gen":3}`))
		case "/rpc/Switch.GetStatus":
			if r.URL.Query().Get("id") == "1" {
				_, _ = w.Write([]byte(`{"apower":1}`))
				return
			}
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()))
	_, err := endpointOf(t, controller, "0").State(ctx)
	if err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), addressOf(server)) {
		t.Errorf("500 error = %v", err)
	}
	if _, err := endpointOf(t, controller, "1").State(ctx); err == nil {
		t.Error("missing output: want error")
	}
}

func TestShellyPinnedGenerationSkipsDetection(t *testing.T) {
	for _, generation := range []int{1, 2} {
		log := &requestLog{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			log.add(r)
			_, _ = w.Write([]byte(`{"ison":true,"output":true,"was_on":true}`))
		}))
		controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()), shelly.WithGeneration(generation))
		if err := endpointOf(t, controller, "0").SetPower(context.Background(), true); err != nil {
			t.Errorf("generation %d: %v", generation, err)
		}
		if log.count("/shelly") != 0 {
			t.Errorf("generation %d: /shelly requested", generation)
		}
		server.Close()
	}
}

func TestShellyDetectionFailureIsRetried(t *testing.T) {
	var mutex sync.Mutex
	failing := true
	log := &requestLog{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		mutex.Lock()
		defer mutex.Unlock()
		if r.URL.Path == "/shelly" {
			if failing {
				http.Error(w, "warming up", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"type":"SHPLG-S"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ison":true}`))
	}))
	defer server.Close()
	controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()))
	endpoint := endpointOf(t, controller, "0")
	if err := endpoint.SetPower(context.Background(), true); err == nil {
		t.Fatal("first call: want detection error")
	}
	mutex.Lock()
	failing = false
	mutex.Unlock()
	if err := endpoint.SetPower(context.Background(), true); err != nil {
		t.Fatalf("second call: %v", err)
	}
	if count := log.count("/shelly"); count != 2 {
		t.Errorf("/shelly fetched %d times, want 2", count)
	}
}

func TestShellyDetectionRejectsUnknownDevice(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"hello":"world"}`))
	}))
	defer server.Close()
	controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()))
	if err := endpointOf(t, controller, "0").SetPower(context.Background(), true); err == nil {
		t.Error("want error for a response that is neither Gen1 nor Gen2+")
	}
}

func TestShellyHonorsContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ison":true}`))
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()), shelly.WithGeneration(1))
	err := endpointOf(t, controller, "0").SetPower(ctx, true)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestShellyEndpointRejectsBadChannel(t *testing.T) {
	controller := shelly.New("10.0.0.5")
	if _, err := controller.Endpoint("x"); err == nil {
		t.Error("want error")
	}
}

func TestShellyCheck(t *testing.T) {
	ctx := context.Background()
	t.Run("gen1 reads relay status only", func(t *testing.T) {
		log := &requestLog{}
		server := gen1Server(log, nil)
		defer server.Close()
		controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()))
		if err := controller.Check(ctx, []string{"0"}); err != nil {
			t.Fatal(err)
		}
		if got := log.all(); len(got) != 2 || got[0] != "/shelly" || got[1] != "/relay/0" {
			t.Errorf("requests = %v", got)
		}
		err := controller.Check(ctx, []string{"0", "7"})
		if err == nil || !strings.Contains(err.Error(), "channel 7") {
			t.Errorf("missing relay error = %v", err)
		}
	})
	t.Run("gen2 reads Switch.GetStatus per channel", func(t *testing.T) {
		log := &requestLog{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			log.add(r)
			switch {
			case r.URL.Path == "/shelly":
				_, _ = w.Write([]byte(`{"gen":2}`))
			case r.URL.Path == "/rpc/Switch.GetStatus" && r.URL.Query().Get("id") != "5":
				_, _ = w.Write([]byte(`{"output":true}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		controller := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client()))
		if err := controller.Check(ctx, []string{"0", "1"}); err != nil {
			t.Fatal(err)
		}
		if got := log.all(); len(got) != 3 || got[1] != "/rpc/Switch.GetStatus?id=0" || got[2] != "/rpc/Switch.GetStatus?id=1" {
			t.Errorf("requests = %v", got)
		}
		err := controller.Check(ctx, []string{"5"})
		if err == nil || !strings.Contains(err.Error(), "channel 5") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("detection failure", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		defer server.Close()
		err := shelly.New(addressOf(server), shelly.WithHTTPClient(server.Client())).Check(ctx, []string{"0"})
		if err == nil || !strings.Contains(err.Error(), "detect generation") {
			t.Errorf("error = %v", err)
		}
	})
}
