package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/kauf"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/netgear"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/shelly"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/driver/tasmota"
)

// probeOrder is fixed, not the registry's order, so results do not depend on
// registration. Shelly goes first because its /shelly is never protected and so
// is unambiguous; Tasmota's 401-means-auth heuristic would also claim a
// password-protected host that is really something else, which is why it must
// not run before the unambiguous detectors.
var probeOrder = []string{shelly.TypeName, tasmota.TypeName, kauf.TypeName, netgear.TypeName}

type jsonProbe struct {
	Address string `json:"address"`
	Type    string `json:"type"`
	Model   string `json:"model,omitempty"`
	Snippet string `json:"snippet"`
}

// cmdProbe needs no config: it only uses the registry and a plain HTTP client.
func (a *app) cmdProbe(ctx context.Context, words []string) int {
	if len(words) != 1 {
		return reportError(a.env, fmt.Errorf("%w: probe takes exactly one address", errUsage))
	}
	address := words[0]
	timeout := config.DefaultTimeout
	if a.options.Timeout > 0 {
		timeout = a.options.Timeout
	}
	client := &http.Client{Timeout: timeout}

	var failures []string
	var firstFailure error
	attempted := 0
	for _, typeName := range probeOrder {
		driver, registered := a.env.Registry.Lookup(typeName)
		if !registered {
			continue
		}
		prober, canProbe := driver.(powerctl.Prober)
		if !canProbe {
			continue
		}
		attemptContext, cancel := context.WithTimeout(ctx, timeout)
		result, err := prober.Probe(attemptContext, client, address)
		cancel()
		attempted++
		switch {
		case err == nil:
			return a.printProbe(address, result)
		case !errors.Is(err, powerctl.ErrNotRecognized):
			failures = append(failures, fmt.Sprintf("  %s: %v\n", typeName, err))
			if firstFailure == nil {
				firstFailure = err
			}
		}
	}

	// Probers turn any answer they do not understand into ErrNotRecognized,
	// so when none of them got that far, nothing answered at all.
	if attempted > 0 && len(failures) == attempted {
		fmt.Fprintf(a.env.Stderr, "pctl: %s: unreachable: %v\n", address, firstFailure)
	} else {
		fmt.Fprintf(a.env.Stderr, "pctl: %s: %v\n", address, powerctl.ErrNotRecognized)
	}
	if a.options.Verbose {
		fmt.Fprint(a.env.Stderr, strings.Join(failures, ""))
	}
	return ExitFailure
}

func (a *app) printProbe(address string, result powerctl.ProbeResult) int {
	detected := result.Type
	if result.Model != "" {
		detected += " " + result.Model
	}
	text := "# detected: " + detected + "\n" + result.Snippet
	value := jsonProbe{Address: address, Type: result.Type, Model: result.Model, Snippet: result.Snippet}
	if err := a.printer.Query(text, value); err != nil {
		return reportError(a.env, err)
	}
	return ExitOK
}
