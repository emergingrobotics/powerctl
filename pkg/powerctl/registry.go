package powerctl

import "fmt"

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
