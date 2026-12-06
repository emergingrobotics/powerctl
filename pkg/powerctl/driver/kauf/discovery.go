package kauf

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
)

const (
	// EntityPrefix starts the object id of the main light of every KAUF
	// firmware: "kauf_bulb" on old firmware, "kauf_bulb_<mac suffix>" on
	// current firmware.
	EntityPrefix = "kauf_bulb"

	lightIDPrefix = "light-"
	stateEvent    = "state"

	// The event stream never ends on its own, so discovery stops at the first
	// match, after this many bytes, or at the timeout. The real bulbs send all
	// entities in a few KiB.
	maxEventStreamBytes = 256 << 10
	maxEventLineBytes   = 64 << 10
	discoveryTimeout    = 5 * time.Second
)

// errNoLight means the stream was readable but held no KAUF light entity.
var errNoLight = errors.New("no kauf_bulb light entity in the event stream")

// isKaufLightID matches the main bulb light and excludes the auxiliary lights
// ("Warm RGB", "Cold RGB") the firmware also exposes.
func isKaufLightID(id string) bool {
	if !strings.HasPrefix(id, lightIDPrefix) {
		return false
	}
	entity := strings.TrimPrefix(id, lightIDPrefix)
	return entity == EntityPrefix || strings.HasPrefix(entity, EntityPrefix+"_")
}

// lightIDOf extracts the entity id from a state event payload. Other entities
// and foreign hosts may send non-JSON data; those cannot name a KAUF light.
func lightIDOf(payload string) (string, bool) {
	var parsed struct {
		ID string `json:"id"`
	}
	if json.Unmarshal([]byte(payload), &parsed) != nil {
		return "", false
	}
	return parsed.ID, true
}

// discoverEntity reads GET /events until the first state event for the main
// bulb light and returns its object id.
func (c *Controller) discoverEntity(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()

	eventsURL := url.URL{Scheme: "http", Host: httpx.URLHost(c.address), Path: "/events"}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, eventsURL.String(), nil)
	if err != nil {
		return "", fmt.Errorf("kauf %s: %w", c.address, err)
	}
	request.Header.Set("Accept", "text/event-stream")
	if err := c.authorize(request); err != nil {
		return "", err
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("kauf %s: %w", c.address, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return "", &httpx.StatusError{Owner: "kauf " + c.address, Subject: "/events", Code: response.StatusCode}
	}

	scanner := bufio.NewScanner(io.LimitReader(response.Body, maxEventStreamBytes))
	scanner.Buffer(make([]byte, 0, 4096), maxEventLineBytes)
	event := ""
	var data []string
	// An event ends at a blank line; its data lines are joined with "\n" per
	// the SSE spec, so a payload split over several lines is reassembled.
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			if event == stateEvent && len(data) > 0 {
				if id, ok := lightIDOf(strings.Join(data, "\n")); ok && isKaufLightID(id) {
					return strings.TrimPrefix(id, lightIDPrefix), nil
				}
			}
			event, data = "", nil
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	// A host that is not ESPHome may send a page with an enormous line or
	// stream past the cap; either says it is not a KAUF bulb, not that the
	// network failed.
	err = scanner.Err()
	if errors.Is(err, bufio.ErrTooLong) || (err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return "", errNoLight
	}
	if err != nil {
		return "", fmt.Errorf("kauf %s: read /events: %w", c.address, err)
	}
	return "", errNoLight
}

// resolveEntity returns channel itself when set. Otherwise it discovers the
// light once; the mutex is held across discovery so concurrent first calls
// make one /events request, and a failure is not cached so the next call
// retries.
func (c *Controller) resolveEntity(ctx context.Context, channel string) (string, error) {
	if channel != "" {
		return channel, nil
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.discovered != "" {
		return c.discovered, nil
	}
	entity, err := c.discoverEntity(ctx)
	if errors.Is(err, errNoLight) {
		return "", fmt.Errorf("kauf %s: %w; set channel explicitly", c.address, err)
	}
	if err != nil {
		return "", err
	}
	c.discovered = entity
	return entity, nil
}
