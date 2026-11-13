package probesnippet_test

import (
	"strings"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/probesnippet"
)

func TestControllerQuotesAddressesThatNeedIt(t *testing.T) {
	for _, address := range []string{"192.168.1.5", "lamp.lab:8080", "[::1]:80"} {
		snippet := probesnippet.Controller("shelly", address, probesnippet.Raw("generation", "2"))
		cfg, err := config.ParseConfig([]byte("version: 1\n" + snippet))
		if err != nil {
			t.Fatalf("%q: %v\n%s", address, err, snippet)
		}
		if got := cfg.Controllers[probesnippet.ControllerKey].Address; got != address {
			t.Errorf("address round trip = %q, want %q", got, address)
		}
	}
	if !strings.HasPrefix(probesnippet.Controller("kauf", "x"), "controllers:\n  changeme:\n    type: kauf\n    address: x\n") {
		t.Error("unexpected layout")
	}
}
