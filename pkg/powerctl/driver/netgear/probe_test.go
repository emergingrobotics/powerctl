package netgear

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	gonetgear "github.com/gherlein/go-netgear/pkg/netgear"
)

type modelClient struct {
	fakeClient
	model string
}

func (c *modelClient) Model() string { return c.model }

func TestNetgearProbe(t *testing.T) {
	t.Run("recognized", func(t *testing.T) {
		var gotAddress string
		var gotTimeout time.Duration
		driver := Driver{probeFactory: func(address string, timeout time.Duration) (poeClient, error) {
			gotAddress, gotTimeout = address, timeout
			return &modelClient{model: "GS308EPP"}, nil
		}}
		var prober powerctl.Prober = driver
		result, err := prober.Probe(context.Background(), &http.Client{Timeout: 3 * time.Second}, "10.0.0.9")
		if err != nil {
			t.Fatal(err)
		}
		if gotAddress != "10.0.0.9" || gotTimeout != 3*time.Second {
			t.Errorf("factory(%q, %s)", gotAddress, gotTimeout)
		}
		if result.Type != "netgear" || result.Model != "GS308EPP" {
			t.Fatalf("result = %+v", result)
		}
		for _, want := range []string{"type: netgear", "address: 10.0.0.9", "password_env: CHANGEME_PASSWORD"} {
			if !strings.Contains(result.Snippet, want) {
				t.Errorf("snippet lacks %q:\n%s", want, result.Snippet)
			}
		}
		cfg, err := config.ParseConfig([]byte("version: 1\n" + result.Snippet))
		if err != nil {
			t.Fatalf("snippet is not valid config: %v\n%s", err, result.Snippet)
		}
		if err := driver.ValidateController(cfg.Controllers["changeme"]); err != nil {
			t.Errorf("snippet fails driver validation: %v", err)
		}
	})

	t.Run("model not detected is not recognized", func(t *testing.T) {
		driver := Driver{probeFactory: func(string, time.Duration) (poeClient, error) {
			return nil, gonetgear.NewModelError("failed to detect switch model", gonetgear.ErrModelNotDetected)
		}}
		_, err := driver.Probe(context.Background(), http.DefaultClient, "10.0.0.9")
		if !errors.Is(err, powerctl.ErrNotRecognized) {
			t.Fatalf("err = %v, want ErrNotRecognized", err)
		}
	})

	t.Run("other failures are real errors", func(t *testing.T) {
		boom := errors.New("connection refused")
		driver := Driver{probeFactory: func(string, time.Duration) (poeClient, error) { return nil, boom }}
		_, err := driver.Probe(context.Background(), http.DefaultClient, "10.0.0.9")
		if !errors.Is(err, boom) || errors.Is(err, powerctl.ErrNotRecognized) {
			t.Fatalf("err = %v", err)
		}
	})
}
