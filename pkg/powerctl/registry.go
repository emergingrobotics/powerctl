package powerctl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// ErrNotRecognized means the address answered, but not as the driver's device
// type. Probers return it so the caller can try the next driver; any other
// error means the probe itself failed.
var ErrNotRecognized = errors.New("device not recognized")

// ProbeResult is what a Prober learned. Snippet is a YAML controllers: block
// that parses as config once wrapped in a version header.
type ProbeResult struct {
	Type, Model, Snippet string
}

// Prober is optionally implemented by a Driver that can identify its device
// type at an unknown address. It needs no config.
type Prober interface {
	Probe(ctx context.Context, client *http.Client, address string) (ProbeResult, error)
}

// Registry maps a controller type name to its driver. It is populated before
// the Manager is built and is not safe for concurrent Add.
type Registry struct {
	drivers map[string]Driver
}

func NewRegistry(drivers ...Driver) (*Registry, error) {
	registry := &Registry{drivers: map[string]Driver{}}
	for _, driver := range drivers {
		if err := registry.Add(driver); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

func (r *Registry) Add(driver Driver) error {
	typeName := driver.Type()
	if _, exists := r.drivers[typeName]; exists {
		return fmt.Errorf("duplicate driver type %q", typeName)
	}
	r.drivers[typeName] = driver
	return nil
}

func (r *Registry) Lookup(typeName string) (Driver, bool) {
	driver, ok := r.drivers[typeName]
	return driver, ok
}
