package powerctl

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/config"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/credentials"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
)

const (
	DefaultConcurrency  = 8
	DefaultCycleOffTime = 5 * time.Second

	cacheDirectoryName = "pctl"
)

// Thing is a named endpoint as presented to callers. Channel is the driver's
// normalized form and Location is a human-readable address of it.
type Thing struct {
	Name, Description, Controller, Channel, Location string
	Aliases                                          []string
	Protect                                          config.ProtectMode
	Capabilities                                     CapabilitySet
	DefaultOn                                        *config.DefaultOn
}

// Manager resolves names to endpoints. Construction does no I/O; controllers
// are opened on first use.
type Manager struct {
	cfg        *config.Config
	registry   *Registry
	vocabulary Vocabulary
	things     map[string]Thing

	clock      Clock
	lookup     credentials.LookupFunc
	httpClient *http.Client
	logger     *slog.Logger
	// loggerSupplied is false for the default discard logger, which must not
	// cost every request a wrapped transport.
	loggerSupplied bool
	concurrency    int
	timeout        time.Duration
	// timeoutForced is set by WithTimeout: an explicit timeout, such as the
	// CLI's -t, overrides every controller's own timeout.
	timeoutForced bool
	cacheDir      string

	controllersMutex sync.Mutex
	controllers      map[string]Controller
	// controllerLocks serializes operations that must not interleave on one
	// device. The map is filled in New and never written afterwards.
	controllerLocks map[string]*sync.Mutex
}

type Option func(*Manager)

func WithClock(clock Clock) Option { return func(m *Manager) { m.clock = clock } }

func WithLookup(lookup credentials.LookupFunc) Option { return func(m *Manager) { m.lookup = lookup } }

func WithHTTPClient(client *http.Client) Option { return func(m *Manager) { m.httpClient = client } }

func WithLogger(logger *slog.Logger) Option {
	return func(m *Manager) {
		m.logger = logger
		m.loggerSupplied = true
	}
}

// WithConcurrency panics on a non-positive value because that is a programming error.
func WithConcurrency(limit int) Option {
	if limit < 1 {
		panic(fmt.Sprintf("powerctl: concurrency must be positive, got %d", limit))
	}
	return func(m *Manager) { m.concurrency = limit }
}

// WithTimeout panics on a non-positive value because that is a programming error.
func WithTimeout(timeout time.Duration) Option {
	if timeout <= 0 {
		panic(fmt.Sprintf("powerctl: timeout must be positive, got %s", timeout))
	}
	return func(m *Manager) {
		m.timeout = timeout
		m.timeoutForced = true
	}
}

func WithCacheDir(dir string) Option { return func(m *Manager) { m.cacheDir = dir } }

// New validates the configuration semantically and returns a Manager. It
// performs no network access.
func New(cfg *config.Config, registry *Registry, options ...Option) (*Manager, error) {
	manager := &Manager{
		cfg:             cfg,
		registry:        registry,
		things:          map[string]Thing{},
		clock:           RealClock{},
		lookup:          os.LookupEnv,
		httpClient:      &http.Client{},
		logger:          slog.New(slog.DiscardHandler),
		concurrency:     DefaultConcurrency,
		timeout:         cfg.Defaults.Timeout,
		controllers:     map[string]Controller{},
		controllerLocks: map[string]*sync.Mutex{},
	}
	if manager.timeout <= 0 {
		manager.timeout = config.DefaultTimeout
	}
	for _, option := range options {
		option(manager)
	}
	if manager.loggerSupplied {
		manager.httpClient = withLoggingTransport(manager.httpClient, manager.logger)
	}

	problems := validateController(manager)
	vocabulary, vocabularyProblems := buildVocabulary(cfg)
	manager.vocabulary = vocabulary
	problems = append(problems, vocabularyProblems...)
	problems = append(problems, buildThings(manager)...)
	problems = append(problems, validateDefaultOn(manager)...)
	problems = append(problems, validateGroupSteps(manager)...)
	if err := errors.Join(problems...); err != nil {
		return nil, err
	}

	for name := range cfg.Controllers {
		manager.controllerLocks[name] = &sync.Mutex{}
	}
	return manager, nil
}

// withLoggingTransport returns a shallow copy so a client the caller supplied
// is never mutated.
func withLoggingTransport(client *http.Client, logger *slog.Logger) *http.Client {
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	wrapped := *client
	wrapped.Transport = httpx.NewLoggingTransport(base, logger)
	return &wrapped
}

func (m *Manager) Config() *config.Config { return m.cfg }

func (m *Manager) Vocabulary() Vocabulary { return m.vocabulary }

// Things returns every thing sorted by name.
func (m *Manager) Things() []Thing {
	things := make([]Thing, 0, len(m.things))
	for _, thing := range m.things {
		things = append(things, thing)
	}
	sort.Slice(things, func(i, j int) bool { return things[i].Name < things[j].Name })
	return things
}

// Thing accepts a thing name or alias in any case.
func (m *Manager) Thing(name string) (Thing, error) {
	target, err := m.cfg.Resolve(name)
	if err != nil {
		return Thing{}, err
	}
	if target.Kind != config.TargetThing {
		return Thing{}, fmt.Errorf("%q is a group, not a thing", target.Name)
	}
	return m.things[target.Name], nil
}

// Endpoint opens the thing's controller on first use and caches it.
func (m *Manager) Endpoint(name string) (Endpoint, error) {
	thing, err := m.Thing(name)
	if err != nil {
		return nil, err
	}
	controller, err := m.openController(thing.Controller)
	if err != nil {
		return nil, err
	}
	return controller.Endpoint(thing.Channel)
}

func (m *Manager) openController(name string) (Controller, error) {
	m.controllersMutex.Lock()
	defer m.controllersMutex.Unlock()
	if controller, opened := m.controllers[name]; opened {
		return controller, nil
	}
	spec := m.cfg.Controllers[name]
	driver, found := m.registry.Lookup(spec.Type)
	if !found {
		return nil, fmt.Errorf("controller %q: unknown type %q", name, spec.Type)
	}
	controller, err := driver.Open(spec, m.driverEnv(spec))
	if err != nil {
		return nil, fmt.Errorf("controller %q: %w", name, err)
	}
	m.controllers[name] = controller
	return controller, nil
}

func (m *Manager) driverEnv(spec config.ControllerSpec) DriverEnv {
	return DriverEnv{
		Credentials: credentials.New(spec.UsernameEnv, spec.PasswordEnv, m.lookup),
		HTTPClient:  m.httpClient,
		Logger:      m.logger,
		Clock:       m.clock,
		Transition:  m.cfg.Defaults.Transition,
		CacheDir:    m.driverCacheDir(spec.Type),
		Timeout:     m.timeoutFor(spec.Name),
	}
}

// timeoutFor is the per-operation timeout for a controller: an explicit
// WithTimeout, else the controller's own timeout, else the default.
func (m *Manager) timeoutFor(controller string) time.Duration {
	if !m.timeoutForced {
		if spec, found := m.cfg.Controllers[controller]; found && spec.Timeout > 0 {
			return spec.Timeout
		}
	}
	return m.timeout
}

// driverCacheDir resolves lazily because an unavailable user cache directory
// must not stop drivers that never use one; they receive an empty path.
func (m *Manager) driverCacheDir(driverType string) string {
	base := m.cacheDir
	if base == "" {
		userCache, err := os.UserCacheDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(userCache, cacheDirectoryName)
	}
	return filepath.Join(base, driverType)
}

// UnsetCredentials lists the environment variables named in config that are
// unset or empty, sorted and unique.
func (m *Manager) UnsetCredentials() []string {
	seen := map[string]bool{}
	for _, spec := range m.cfg.Controllers {
		for _, variable := range credentials.New(spec.UsernameEnv, spec.PasswordEnv, m.lookup).Unset() {
			seen[variable] = true
		}
	}
	unset := make([]string, 0, len(seen))
	for variable := range seen {
		unset = append(unset, variable)
	}
	sort.Strings(unset)
	return unset
}

func sortedKeys[V any](entries map[string]V) []string {
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func locationOf(spec config.ControllerSpec, channel string) string {
	// A driver may leave the channel empty when the device has one entity it
	// finds itself, so there is nothing to append.
	if channel == "" {
		if spec.Inline {
			return fmt.Sprintf("%s@%s", spec.Type, spec.Address)
		}
		return spec.Name
	}
	if spec.Inline {
		return fmt.Sprintf("%s@%s/%s", spec.Type, spec.Address, channel)
	}
	return fmt.Sprintf("%s:%s", spec.Name, channel)
}
