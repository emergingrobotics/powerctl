package powerctl

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// Checker is optional on a Controller. Check confirms the device is reachable,
// credentials are accepted and every channel exists, without changing state.
type Checker interface {
	Check(ctx context.Context, channels []string) error
}

// CheckResult is the outcome of checking one controller. Channels are the
// normalized channels of the things configured on it, sorted.
type CheckResult struct {
	Controller string
	Channels   []string
	Err        error
}

// Check reaches every controller that at least one thing uses, concurrently
// and bounded by the Manager's concurrency, and returns results sorted by
// controller. A controller without Checker is read with State per channel.
func (m *Manager) Check(ctx context.Context) []CheckResult {
	channelsByController := map[string][]string{}
	for _, thing := range m.Things() {
		channelsByController[thing.Controller] = append(channelsByController[thing.Controller], thing.Channel)
	}
	names := sortedKeys(channelsByController)
	results := make([]CheckResult, len(names))
	slots := make(chan struct{}, m.concurrency)
	var group sync.WaitGroup
	for index, name := range names {
		channels := channelsByController[name]
		sort.Strings(channels)
		results[index] = CheckResult{Controller: name, Channels: channels}
		group.Add(1)
		go func() {
			defer group.Done()
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				results[index].Err = ctx.Err()
				return
			}
			defer func() { <-slots }()
			results[index].Err = m.checkController(ctx, name, channels)
		}()
	}
	group.Wait()
	return results
}

// checkController holds the controller lock so a check never interleaves with
// an operation on the same device.
func (m *Manager) checkController(ctx context.Context, name string, channels []string) error {
	lock := m.controllerLocks[name]
	lock.Lock()
	defer lock.Unlock()

	controller, err := m.openController(name)
	if err != nil {
		return err
	}
	checkContext, cancel := context.WithTimeout(ctx, m.timeoutFor(name))
	defer cancel()
	if checker, supported := controller.(Checker); supported {
		return checker.Check(checkContext, channels)
	}
	for _, channel := range channels {
		endpoint, err := controller.Endpoint(channel)
		if err != nil {
			return fmt.Errorf("channel %s: %w", channel, err)
		}
		if _, err := endpoint.State(checkContext); err != nil {
			return fmt.Errorf("channel %s: %w", channel, err)
		}
	}
	return nil
}
