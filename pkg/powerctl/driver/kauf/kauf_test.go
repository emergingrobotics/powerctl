package kauf_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/kauf"
)

type recorded struct {
	method string
	uri    string
	user   string
	pass   string
}

type fakeBulb struct {
	mutex    sync.Mutex
	requests []recorded
	state    string
	status   int
}

func (b *fakeBulb) all() []recorded {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return append([]recorded(nil), b.requests...)
}

func newBulb(t *testing.T, state string) (*fakeBulb, string) {
	t.Helper()
	bulb := &fakeBulb{state: state}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		bulb.mutex.Lock()
		bulb.requests = append(bulb.requests, recorded{r.Method, r.URL.EscapedPath() + queryOf(r), user, pass})
		status := bulb.status
		bulb.mutex.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(bulb.state))
		}
	}))
	t.Cleanup(server.Close)
	return bulb, strings.TrimPrefix(server.URL, "http://")
}

func queryOf(r *http.Request) string {
	if r.URL.RawQuery == "" {
		return ""
	}
	return "?" + r.URL.RawQuery
}

type bulbEndpoint interface {
	powerctl.Switcher
	powerctl.Dimmer
	powerctl.Colorer
	powerctl.ColorTemperer
}

func endpointOf(t *testing.T, controller *kauf.Controller, channel string) bulbEndpoint {
	t.Helper()
	endpoint, err := controller.Endpoint(channel)
	if err != nil {
		t.Fatal(err)
	}
	typed, ok := endpoint.(bulbEndpoint)
	if !ok {
		t.Fatalf("endpoint %T lacks lighting interfaces", endpoint)
	}
	return typed
}

func lookupOf(values map[string]string) credentials.LookupFunc {
	return func(name string) (string, bool) {
		value, present := values[name]
		return value, present
	}
}

func TestKaufDriverValidation(t *testing.T) {
	driver := kauf.Driver{}
	if driver.Type() != "kauf" || kauf.TypeName != "kauf" {
		t.Fatalf("Type = %q", driver.Type())
	}
	base := config.ControllerSpec{Name: "bulb", Address: "10.0.0.5"}
	for _, scheme := range []string{"", "object_id", "name"} {
		spec := base
		spec.URLScheme = scheme
		if err := driver.ValidateController(spec); err != nil {
			t.Errorf("url_scheme %q rejected: %v", scheme, err)
		}
	}
	rejected := map[string]config.ControllerSpec{
		"bad scheme":   {Name: "bulb", Address: "x", URLScheme: "id"},
		"capabilities": {Name: "bulb", Address: "x", Capabilities: []string{"power"}},
		"no address":   {Name: "bulb"},
		"generation":   {Name: "bulb", Address: "x", Generation: "2"},
	}
	for label, spec := range rejected {
		err := driver.ValidateController(spec)
		if err == nil || !strings.Contains(err.Error(), `"bulb"`) {
			t.Errorf("%s: error = %v, want error naming the controller", label, err)
		}
	}

	channel, err := driver.NormalizeChannel(base, "")
	if err != nil || channel != "" {
		t.Errorf("NormalizeChannel(\"\") = %q, %v, want empty (auto-discovered)", channel, err)
	}
	nameScheme := base
	nameScheme.URLScheme = "name"
	if _, err := driver.NormalizeChannel(nameScheme, ""); err == nil || !strings.Contains(err.Error(), "channel") {
		t.Errorf("name scheme without channel: error = %v, want one asking for channel", err)
	}
	if channel, err = driver.NormalizeChannel(base, "Desk Lamp"); err != nil || channel != "Desk Lamp" {
		t.Errorf("NormalizeChannel(name) = %q, %v", channel, err)
	}
	want := powerctl.NewCapabilitySet(powerctl.CapPower, powerctl.CapCycle, powerctl.CapBrightness, powerctl.CapColor, powerctl.CapColorTemp)
	if got := driver.Capabilities(base, ""); got != want {
		t.Errorf("Capabilities = %v, want %v", got.Names(), want.Names())
	}
}

func TestKaufCommands(t *testing.T) {
	ctx := context.Background()
	rgb := powerctl.RGB{R: 255}
	testCases := []struct {
		name string
		act  func(bulbEndpoint) error
		want string
	}{
		{"on", func(e bulbEndpoint) error { return e.SetPower(ctx, true) }, "/light/kauf_bulb/turn_on"},
		{"off", func(e bulbEndpoint) error { return e.SetPower(ctx, false) }, "/light/kauf_bulb/turn_off"},
		{"brightness 50", func(e bulbEndpoint) error { return e.SetBrightness(ctx, 50) }, "/light/kauf_bulb/turn_on?brightness=128"},
		{"brightness 100", func(e bulbEndpoint) error { return e.SetBrightness(ctx, 100) }, "/light/kauf_bulb/turn_on?brightness=255"},
		{"brightness 30", func(e bulbEndpoint) error { return e.SetBrightness(ctx, 30) }, "/light/kauf_bulb/turn_on?brightness=77"},
		{"color", func(e bulbEndpoint) error { return e.SetColor(ctx, rgb) }, "/light/kauf_bulb/turn_on?r=255&g=0&b=0"},
		{"ct", func(e bulbEndpoint) error { return e.SetColorTemperature(ctx, 2700) }, "/light/kauf_bulb/turn_on?color_temp=370"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			bulb, address := newBulb(t, "")
			if err := testCase.act(endpointOf(t, kauf.New(address), "kauf_bulb")); err != nil {
				t.Fatal(err)
			}
			got := bulb.all()
			if len(got) != 1 || got[0].method != http.MethodPost || got[0].uri != testCase.want {
				t.Fatalf("requests = %+v, want POST %s", got, testCase.want)
			}
		})
	}
}

func TestKaufTransition(t *testing.T) {
	ctx := context.Background()
	bulb, address := newBulb(t, "")
	endpoint := endpointOf(t, kauf.New(address, kauf.WithTransition(1500*time.Millisecond)), "kauf_bulb")
	if err := endpoint.SetPower(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := endpoint.SetBrightness(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := endpoint.SetPower(ctx, false); err != nil {
		t.Fatal(err)
	}
	requests := bulb.all()
	if len(requests) != 3 {
		t.Fatalf("requests = %+v, want 3", requests)
	}
	want := []string{
		"/light/kauf_bulb/turn_on?transition=1.5",
		"/light/kauf_bulb/turn_on?brightness=255&transition=1.5",
		"/light/kauf_bulb/turn_off",
	}
	for index, request := range requests {
		if request.uri != want[index] {
			t.Errorf("request %d = %s, want %s", index, request.uri, want[index])
		}
	}
}

func TestKaufURLScheme(t *testing.T) {
	bulb, address := newBulb(t, "")
	endpoint := endpointOf(t, kauf.New(address, kauf.WithURLScheme("name")), "Kauf Bulb")
	if err := endpoint.SetPower(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	requests := bulb.all()
	if len(requests) != 1 || requests[0].uri != "/light/Kauf%20Bulb/turn_on" {
		t.Errorf("requests = %+v", requests)
	}
}

func TestKaufState(t *testing.T) {
	ctx := context.Background()
	t.Run("rgb", func(t *testing.T) {
		bulb, address := newBulb(t, `{"state":"ON","brightness":128,"color_mode":"rgb","color":{"r":255,"g":0,"b":0}}`)
		state, err := endpointOf(t, kauf.New(address), "kauf_bulb").State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := bulb.all(); len(got) != 1 || got[0].method != http.MethodGet || got[0].uri != "/light/kauf_bulb" {
			t.Errorf("requests = %+v", got)
		}
		if !state.On || state.Brightness == nil || *state.Brightness != 50 || state.Kelvin != nil ||
			state.Color == nil || *state.Color != (powerctl.RGB{R: 255}) {
			t.Errorf("state = %+v", state)
		}
	})
	t.Run("color temperature", func(t *testing.T) {
		_, address := newBulb(t, `{"state":"ON","brightness":255,"color_mode":"color_temp","color_temp":370}`)
		state, err := endpointOf(t, kauf.New(address), "kauf_bulb").State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if state.Kelvin == nil || *state.Kelvin != 2703 || state.Color != nil || *state.Brightness != 100 {
			t.Errorf("state = %+v", state)
		}
	})
	t.Run("off", func(t *testing.T) {
		_, address := newBulb(t, `{"state":"OFF"}`)
		state, err := endpointOf(t, kauf.New(address), "kauf_bulb").State(ctx)
		if err != nil || state.On || state.Brightness != nil {
			t.Errorf("state = %+v, %v", state, err)
		}
	})
	t.Run("bad state value", func(t *testing.T) {
		_, address := newBulb(t, `{"state":"MAYBE"}`)
		if _, err := endpointOf(t, kauf.New(address), "kauf_bulb").State(ctx); err == nil || !strings.Contains(err.Error(), "MAYBE") {
			t.Errorf("error = %v", err)
		}
	})
}

func TestKaufHTTPFailure(t *testing.T) {
	bulb, address := newBulb(t, "")
	bulb.status = http.StatusNotFound
	err := endpointOf(t, kauf.New(address), "kauf_bulb").SetPower(context.Background(), true)
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") || !strings.Contains(err.Error(), address) {
		t.Errorf("error = %v", err)
	}
}

func TestKaufBasicAuth(t *testing.T) {
	ctx := context.Background()
	lookup := lookupOf(map[string]string{"K_USER": "greg", "K_PASS": "s3cret"})
	t.Run("sent when password set", func(t *testing.T) {
		bulb, address := newBulb(t, "")
		controller := kauf.New(address, kauf.WithCredentials(credentials.New("K_USER", "K_PASS", lookup)))
		if err := endpointOf(t, controller, "kauf_bulb").SetPower(ctx, true); err != nil {
			t.Fatal(err)
		}
		requests := bulb.all()
		if len(requests) != 1 || requests[0].user != "greg" || requests[0].pass != "s3cret" {
			t.Errorf("requests = %+v", requests)
		}
	})
	t.Run("absent without password_env", func(t *testing.T) {
		bulb, address := newBulb(t, "")
		if err := endpointOf(t, kauf.New(address), "kauf_bulb").SetPower(ctx, true); err != nil {
			t.Fatal(err)
		}
		requests := bulb.all()
		if len(requests) != 1 || requests[0].user != "" || requests[0].pass != "" {
			t.Errorf("requests = %+v", requests)
		}
	})
	t.Run("password needs username", func(t *testing.T) {
		bulb, address := newBulb(t, "")
		controller := kauf.New(address, kauf.WithCredentials(credentials.New("", "K_PASS", lookup)))
		err := endpointOf(t, controller, "kauf_bulb").SetPower(ctx, true)
		if err == nil || !strings.Contains(err.Error(), "username_env") || len(bulb.all()) != 0 {
			t.Errorf("error = %v, requests = %v", err, bulb.all())
		}
	})
	t.Run("unset variable fails lazily", func(t *testing.T) {
		_, address := newBulb(t, "")
		controller := kauf.New(address, kauf.WithCredentials(credentials.New("K_USER", "K_MISSING", lookup)))
		err := endpointOf(t, controller, "kauf_bulb").SetPower(ctx, true)
		if err == nil || !strings.Contains(err.Error(), "K_MISSING") {
			t.Errorf("error = %v", err)
		}
	})
}

func TestKaufOpen(t *testing.T) {
	bulb, address := newBulb(t, "")
	spec := config.ControllerSpec{Name: "bulb", Type: "kauf", Address: address, URLScheme: "name"}
	controller, err := kauf.Driver{}.Open(spec, powerctl.DriverEnv{
		Credentials: credentials.New("", "", lookupOf(nil)),
		Transition:  2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := controller.Endpoint("Lamp")
	if err != nil {
		t.Fatal(err)
	}
	if err := endpoint.SetPower(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	requests := bulb.all()
	if len(requests) != 1 || requests[0].uri != "/light/Lamp/turn_on?transition=2" {
		t.Errorf("requests = %+v", requests)
	}
}

func TestKaufStateColorModes(t *testing.T) {
	const color = `"color":{"r":1,"g":2,"b":3}`
	testCases := []struct {
		mode       string
		wantKelvin bool
		wantColor  bool
	}{
		{"cold_warm_white", true, false},
		{"color_temperature", true, false},
		{"color_temp", true, false},
		{"rgb_color_temperature", true, false},
		{"rgb", false, true},
		{"rgb_cold_warm_white", false, true},
		{"white", false, false},
		{"brightness", false, false},
		{"onoff", false, false},
		{"mystery", false, false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.mode, func(t *testing.T) {
			_, address := newBulb(t, `{"state":"ON","color_mode":"`+testCase.mode+`","color_temp":370,`+color+`}`)
			state, err := endpointOf(t, kauf.New(address), "kauf_bulb").State(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if (state.Kelvin != nil) != testCase.wantKelvin || (state.Color != nil) != testCase.wantColor {
				t.Fatalf("state = %+v, want kelvin=%t color=%t", state, testCase.wantKelvin, testCase.wantColor)
			}
			if state.Kelvin != nil && *state.Kelvin != 2703 {
				t.Errorf("kelvin = %d, want 2703", *state.Kelvin)
			}
		})
	}
}

func TestKaufCheck(t *testing.T) {
	ctx := context.Background()
	bulb, address := newBulb(t, `{"state":"ON"}`)
	if err := kauf.New(address).Check(ctx, []string{"kauf_bulb"}); err != nil {
		t.Fatal(err)
	}
	if got := bulb.all(); len(got) != 1 || got[0].method != http.MethodGet || got[0].uri != "/light/kauf_bulb" {
		t.Errorf("requests = %+v", got)
	}
	bulb.status = http.StatusNotFound
	err := kauf.New(address).Check(ctx, []string{"kauf_bulb"})
	if err == nil || !strings.Contains(err.Error(), "kauf_bulb") || !strings.Contains(err.Error(), "404") {
		t.Errorf("error = %v", err)
	}
}

const realEvents = `retry: 30000
id: 106084571
event: ping
data: {"title":"Kauf Bulb 59629d","proj_n":"Kauf.RGBWW","proj_v":"1.99(f)","hostname":"kauf-bulb-59629d"}

event: state
data: {"name_id":"binary_sensor/4MiB","id":"binary_sensor-4mib","domain":"binary_sensor"}

event: state
data: {"name_id":"light/Warm RGB","id":"light-warm_rgb","domain":"light"}

event: state
data: {"name_id":"light/Cold RGB","id":"light-cold_rgb","domain":"light"}

event: state
data: {"name_id":"light/Kauf Bulb 59629d","id":"light-kauf_bulb_59629d","domain":"light"}

`

const oldFirmwareEvents = `event: ping
data: {"title":"Kauf Bulb"}

event: state
data: {"name_id":"light/Kauf Bulb","id":"light-kauf_bulb","domain":"light"}

`

// eventsBulb serves /events from the given stream and then holds the
// connection open like ESPHome does, or closes it when hold is false. Other
// paths are recorded and answered with an empty 200.
type eventsBulb struct {
	mutex        sync.Mutex
	eventsHits   int
	otherRequest []string
}

func (b *eventsBulb) others() []string {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return append([]string(nil), b.otherRequest...)
}

func (b *eventsBulb) hits() int {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.eventsHits
}

func newEventsBulb(t *testing.T, events string, hold bool) (*eventsBulb, string) {
	t.Helper()
	bulb := &eventsBulb{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bulb.mutex.Lock()
		defer bulb.mutex.Unlock()
		if r.URL.Path != "/events" {
			bulb.otherRequest = append(bulb.otherRequest, r.Method+" "+r.URL.EscapedPath()+queryOf(r))
			_, _ = w.Write([]byte(`{"state":"ON"}`))
			return
		}
		bulb.eventsHits++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(events))
		w.(http.Flusher).Flush()
		if hold {
			bulb.mutex.Unlock()
			<-r.Context().Done()
			bulb.mutex.Lock()
		}
	}))
	t.Cleanup(server.Close)
	return bulb, strings.TrimPrefix(server.URL, "http://")
}

func TestKaufDiscovery(t *testing.T) {
	ctx := context.Background()

	t.Run("picks the main light and returns while the stream stays open", func(t *testing.T) {
		bulb, address := newEventsBulb(t, realEvents, true)
		endpoint := endpointOf(t, kauf.New(address), "")
		started := time.Now()
		if err := endpoint.SetPower(ctx, true); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(started); elapsed > 3*time.Second {
			t.Errorf("discovery took %s, want prompt return", elapsed)
		}
		if got := bulb.others(); len(got) != 1 || got[0] != "POST /light/kauf_bulb_59629d/turn_on" {
			t.Errorf("requests = %v", got)
		}
	})

	t.Run("old firmware entity", func(t *testing.T) {
		bulb, address := newEventsBulb(t, oldFirmwareEvents, true)
		if err := endpointOf(t, kauf.New(address), "").SetPower(ctx, false); err != nil {
			t.Fatal(err)
		}
		if got := bulb.others(); len(got) != 1 || got[0] != "POST /light/kauf_bulb/turn_off" {
			t.Errorf("requests = %v", got)
		}
	})

	t.Run("state and brightness use the discovered entity", func(t *testing.T) {
		bulb, address := newEventsBulb(t, realEvents, true)
		endpoint := endpointOf(t, kauf.New(address), "")
		if _, err := endpoint.State(ctx); err != nil {
			t.Fatal(err)
		}
		if err := endpoint.SetBrightness(ctx, 100); err != nil {
			t.Fatal(err)
		}
		got := bulb.others()
		if len(got) != 2 || got[0] != "GET /light/kauf_bulb_59629d" || got[1] != "POST /light/kauf_bulb_59629d/turn_on?brightness=255" {
			t.Errorf("requests = %v", got)
		}
	})

	t.Run("discovered once across calls", func(t *testing.T) {
		bulb, address := newEventsBulb(t, realEvents, true)
		endpoint := endpointOf(t, kauf.New(address), "")
		for range 3 {
			if err := endpoint.SetPower(ctx, true); err != nil {
				t.Fatal(err)
			}
		}
		if hits := bulb.hits(); hits != 1 {
			t.Errorf("/events hits = %d, want 1", hits)
		}
	})

	t.Run("no matching light names the address and channel, then retries", func(t *testing.T) {
		bulb, address := newEventsBulb(t, "event: ping\ndata: {}\n\nevent: state\ndata: {\"id\":\"light-warm_rgb\"}\n\n", false)
		endpoint := endpointOf(t, kauf.New(address), "")
		for attempt := 1; attempt <= 2; attempt++ {
			err := endpoint.SetPower(ctx, true)
			if err == nil || !strings.Contains(err.Error(), address) || !strings.Contains(err.Error(), "channel") {
				t.Fatalf("attempt %d: error = %v", attempt, err)
			}
		}
		if hits := bulb.hits(); hits != 2 {
			t.Errorf("/events hits = %d, want 2 (failure is not cached)", hits)
		}
		if got := bulb.others(); len(got) != 0 {
			t.Errorf("light requests = %v, want none", got)
		}
	})

	t.Run("explicit channel never reads events", func(t *testing.T) {
		bulb, address := newEventsBulb(t, realEvents, true)
		if err := endpointOf(t, kauf.New(address), "kauf_bulb").SetPower(ctx, true); err != nil {
			t.Fatal(err)
		}
		if hits := bulb.hits(); hits != 0 {
			t.Errorf("/events hits = %d, want 0", hits)
		}
	})

	t.Run("check uses the discovered entity", func(t *testing.T) {
		bulb, address := newEventsBulb(t, realEvents, true)
		if err := kauf.New(address).Check(ctx, []string{""}); err != nil {
			t.Fatal(err)
		}
		if got := bulb.others(); len(got) != 1 || got[0] != "GET /light/kauf_bulb_59629d" {
			t.Errorf("requests = %v", got)
		}
	})
}

func TestKaufDiscoveryEdgeStreams(t *testing.T) {
	ctx := context.Background()

	t.Run("split data frame is reassembled", func(t *testing.T) {
		bulb, address := newEventsBulb(t, "event: state\ndata: {\"name_id\":\"light/Kauf Bulb\",\ndata: \"id\":\"light-kauf_bulb_ab12\"}\n\n", true)
		if err := endpointOf(t, kauf.New(address), "").SetPower(ctx, true); err != nil {
			t.Fatal(err)
		}
		if got := bulb.others(); len(got) != 1 || got[0] != "POST /light/kauf_bulb_ab12/turn_on" {
			t.Errorf("requests = %v", got)
		}
	})

	t.Run("stream past the byte cap asks for channel", func(t *testing.T) {
		filler := strings.Repeat("event: state\ndata: {\"id\":\"light-warm_rgb\"}\n\n", 8000)
		_, address := newEventsBulb(t, filler, false)
		err := endpointOf(t, kauf.New(address), "").SetPower(ctx, true)
		if err == nil || !strings.Contains(err.Error(), "set channel") {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("single oversize line asks for channel", func(t *testing.T) {
		_, address := newEventsBulb(t, "data: "+strings.Repeat("x", 70<<10)+"\n", false)
		err := endpointOf(t, kauf.New(address), "").SetPower(ctx, true)
		if err == nil || !strings.Contains(err.Error(), "set channel") {
			t.Fatalf("error = %v", err)
		}
	})
}
