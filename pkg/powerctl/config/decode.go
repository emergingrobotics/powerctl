package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const supportedVersion = 1

var nameExpression = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

const literalCredentialsMessage = "literal credentials are not allowed; name an environment variable with username_env / password_env"

type rawConfig struct {
	Version     int                      `yaml:"version"`
	GroupsFile  string                   `yaml:"groups_file"`
	Groups      yaml.Node                `yaml:"groups"`
	Defaults    rawDefaults              `yaml:"defaults"`
	Controllers map[string]rawController `yaml:"controllers"`
	Things      map[string]rawThing      `yaml:"things"`
	Colors      map[string]rawColor      `yaml:"colors"`
	Levels      map[string]int           `yaml:"levels"`
}

type rawDefaults struct {
	Timeout    string `yaml:"timeout"`
	Transition string `yaml:"transition"`
	Protect    string `yaml:"protect"`
}

type rawController struct {
	Type         string    `yaml:"type"`
	Address      string    `yaml:"address"`
	Generation   string    `yaml:"generation"`
	UsernameEnv  string    `yaml:"username_env"`
	PasswordEnv  string    `yaml:"password_env"`
	URLScheme    string    `yaml:"url_scheme"`
	Capabilities []string  `yaml:"capabilities"`
	Timeout      string    `yaml:"timeout"`
	Username     yaml.Node `yaml:"username"`
	Password     yaml.Node `yaml:"password"`
}

type rawThing struct {
	Description string     `yaml:"description"`
	Controller  string     `yaml:"controller"`
	Channel     yaml.Node  `yaml:"channel"`
	Aliases     []string   `yaml:"aliases"`
	Protect     string     `yaml:"protect"`
	DefaultOn   *DefaultOn `yaml:"default_on"`

	// Inline controller fields, used when Controller is empty.
	rawController `yaml:",inline"`
}

type rawColor struct {
	RGB    string `yaml:"rgb"`
	HSB    string `yaml:"hsb"`
	Kelvin *int   `yaml:"kelvin"`
}

// ParseConfig decodes and structurally validates the main config. Cross
// references between files and semantic checks are left to later stages.
func ParseConfig(data []byte) (*Config, error) {
	var raw rawConfig
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("config: %w", err)
	}
	if raw.Version != supportedVersion {
		return nil, fmt.Errorf("config: unsupported version %d, want %d", raw.Version, supportedVersion)
	}
	if raw.Groups.Kind != 0 {
		return nil, errors.New("config: groups are not allowed in the main config; define them in the groups file")
	}

	cfg := &Config{
		Version:     raw.Version,
		GroupsFile:  raw.GroupsFile,
		Controllers: map[string]ControllerSpec{},
		Things:      map[string]Thing{},
		Colors:      map[string]ColorSpec{},
		Levels:      map[string]int{},
	}
	if err := decodeDefaults(raw.Defaults, &cfg.Defaults); err != nil {
		return nil, err
	}
	if err := decodeControllers(raw.Controllers, cfg); err != nil {
		return nil, err
	}
	if err := decodeThings(raw.Things, cfg); err != nil {
		return nil, err
	}
	if err := decodeColors(raw.Colors, cfg); err != nil {
		return nil, err
	}
	if err := decodeLevels(raw.Levels, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func decodeDefaults(raw rawDefaults, defaults *Defaults) error {
	defaults.Timeout = DefaultTimeout
	if raw.Timeout != "" {
		timeout, err := time.ParseDuration(raw.Timeout)
		if err != nil || timeout <= 0 {
			return fmt.Errorf("config: defaults.timeout %q is not a positive duration", raw.Timeout)
		}
		defaults.Timeout = timeout
	}
	if raw.Transition != "" {
		transition, err := time.ParseDuration(raw.Transition)
		if err != nil || transition < 0 {
			return fmt.Errorf("config: defaults.transition %q is not a non-negative duration", raw.Transition)
		}
		defaults.Transition = transition
	}
	protect, err := parseProtect(raw.Protect, ProtectNever)
	if err != nil {
		return fmt.Errorf("config: defaults: %w", err)
	}
	defaults.Protect = protect
	return nil
}

func parseProtect(value string, fallback ProtectMode) (ProtectMode, error) {
	switch mode := ProtectMode(value); mode {
	case "":
		return fallback, nil
	case ProtectNever, ProtectConfirm, ProtectForce:
		return mode, nil
	}
	return "", fmt.Errorf("invalid protect mode %q, want never, confirm or force", value)
}

// lowercaseKeys returns the sorted keys of a raw map keyed by lowercased
// name, failing on invalid or duplicate names so errors are deterministic.
func lowercaseKeys[V any](kind string, entries map[string]V) (map[string]string, []string, error) {
	original := map[string]string{}
	var names []string
	rawKeys := make([]string, 0, len(entries))
	for key := range entries {
		rawKeys = append(rawKeys, key)
	}
	sort.Strings(rawKeys)
	for _, key := range rawKeys {
		name := strings.ToLower(key)
		if err := checkName(kind, name); err != nil {
			return nil, nil, err
		}
		if previous, seen := original[name]; seen {
			return nil, nil, fmt.Errorf("config: duplicate %s name %q (also written as %q)", kind, name, previous)
		}
		original[name] = key
		names = append(names, name)
	}
	sort.Strings(names)
	return original, names, nil
}

func checkName(kind, name string) error {
	if !nameExpression.MatchString(name) {
		return fmt.Errorf("config: invalid name %q for %s: must match %s", name, kind, nameExpression)
	}
	return nil
}

func decodeControllers(raws map[string]rawController, cfg *Config) error {
	original, names, err := lowercaseKeys("controller", raws)
	if err != nil {
		return err
	}
	for _, name := range names {
		raw := raws[original[name]]
		if err := checkController(name, raw); err != nil {
			return err
		}
		cfg.Controllers[name] = controllerSpec(name, raw, false)
	}
	return nil
}

func checkController(name string, raw rawController) error {
	if raw.Username.Kind != 0 || raw.Password.Kind != 0 {
		return fmt.Errorf("config: %q: %s", name, literalCredentialsMessage)
	}
	if raw.Type == "" {
		return fmt.Errorf("config: %q: missing type", name)
	}
	if raw.Address == "" {
		return fmt.Errorf("config: %q: missing address", name)
	}
	if err := checkAddress(raw.Address); err != nil {
		return fmt.Errorf("config: %q: address %q %w", name, raw.Address, err)
	}
	if raw.Timeout != "" {
		if timeout, err := time.ParseDuration(raw.Timeout); err != nil || timeout <= 0 {
			return fmt.Errorf("config: %q: timeout %q is not a positive duration", name, raw.Timeout)
		}
	}
	return nil
}

var hostnameExpression = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

var errAddressForm = errors.New("must be host or host:port, with no scheme, path, query or credentials; an IPv6 address with a port is bracketed, as in [fe80::1]:80")

// checkAddress accepts host or host:port, where host is a hostname, an IPv4
// address or an IPv6 literal. Drivers splice the address into a URL, so
// anything that would change the URL's meaning, such as a scheme, a path or
// userinfo, is refused here rather than producing a request to the wrong place.
func checkAddress(address string) error {
	if _, err := netip.ParseAddr(address); err == nil {
		return nil
	}
	bracketed := strings.HasPrefix(address, "[")
	host := address
	if bracketed || strings.Contains(address, ":") {
		splitHost, port, err := net.SplitHostPort(address)
		if err != nil {
			return errAddressForm
		}
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return errAddressForm
		}
		host = splitHost
	}
	ip, err := netip.ParseAddr(host)
	switch {
	case bracketed && (err != nil || !ip.Is6()):
		return errAddressForm
	case bracketed, err == nil && ip.Is4():
		return nil
	case !hostnameExpression.MatchString(host):
		return errAddressForm
	}
	return nil
}

// controllerSpec expects raw to have passed checkController.
func controllerSpec(name string, raw rawController, inline bool) ControllerSpec {
	var timeout time.Duration
	if raw.Timeout != "" {
		timeout, _ = time.ParseDuration(raw.Timeout)
	}
	return ControllerSpec{
		Name:         name,
		Type:         raw.Type,
		Address:      raw.Address,
		Generation:   raw.Generation,
		UsernameEnv:  raw.UsernameEnv,
		PasswordEnv:  raw.PasswordEnv,
		URLScheme:    raw.URLScheme,
		Capabilities: raw.Capabilities,
		Timeout:      timeout,
		Inline:       inline,
	}
}

func decodeThings(raws map[string]rawThing, cfg *Config) error {
	original, names, err := lowercaseKeys("thing", raws)
	if err != nil {
		return err
	}
	for _, name := range names {
		raw := raws[original[name]]
		thing, err := buildThing(name, raw, cfg)
		if err != nil {
			return err
		}
		cfg.Things[name] = thing
	}
	return nil
}

func buildThing(name string, raw rawThing, cfg *Config) (Thing, error) {
	protect, err := parseProtect(raw.Protect, cfg.Defaults.Protect)
	if err != nil {
		return Thing{}, fmt.Errorf("config: thing %q: %w", name, err)
	}
	channel, err := channelText(&raw.Channel)
	if err != nil {
		return Thing{}, fmt.Errorf("config: thing %q: %w", name, err)
	}
	aliases := make([]string, 0, len(raw.Aliases))
	for _, alias := range raw.Aliases {
		lowered := strings.ToLower(alias)
		if err := checkName(fmt.Sprintf("alias of %q", name), lowered); err != nil {
			return Thing{}, err
		}
		aliases = append(aliases, lowered)
	}

	controller := strings.ToLower(raw.Controller)
	hasInline := raw.Type != ""
	switch {
	case controller != "" && hasInline:
		return Thing{}, fmt.Errorf("config: thing %q sets both controller and an inline type", name)
	case controller == "" && !hasInline:
		return Thing{}, fmt.Errorf("config: thing %q needs a controller (or an inline type and address)", name)
	case controller != "" && hasInlineFields(raw.rawController):
		return Thing{}, fmt.Errorf("config: thing %q sets a controller and inline controller fields", name)
	}
	if hasInline {
		if err := checkController(name, raw.rawController); err != nil {
			return Thing{}, err
		}
		if _, exists := cfg.Controllers[name]; exists {
			return Thing{}, fmt.Errorf("config: inline thing %q collides with controller name %q", name, name)
		}
		cfg.Controllers[name] = controllerSpec(name, raw.rawController, true)
		controller = name
	}
	return Thing{
		Name:        name,
		Description: raw.Description,
		Controller:  controller,
		Channel:     channel,
		Aliases:     aliases,
		Protect:     protect,
		DefaultOn:   raw.DefaultOn,
	}, nil
}

func hasInlineFields(raw rawController) bool {
	return raw.Address != "" || raw.Generation != "" || raw.UsernameEnv != "" || raw.PasswordEnv != "" ||
		raw.URLScheme != "" || raw.Capabilities != nil || raw.Username.Kind != 0 || raw.Password.Kind != 0
}

func channelText(node *yaml.Node) (string, error) {
	if node.Kind == 0 {
		return "", nil
	}
	if node.Kind != yaml.ScalarNode {
		return "", errors.New("channel must be a scalar (number or string)")
	}
	return node.Value, nil
}

func decodeColors(raws map[string]rawColor, cfg *Config) error {
	original, names, err := lowercaseKeys("color", raws)
	if err != nil {
		return err
	}
	for _, name := range names {
		raw := raws[original[name]]
		count := 0
		spec := ColorSpec{RGB: raw.RGB, HSB: raw.HSB}
		for _, present := range []bool{raw.RGB != "", raw.HSB != "", raw.Kelvin != nil} {
			if present {
				count++
			}
		}
		if count != 1 {
			return fmt.Errorf("config: color %q must set exactly one of rgb, hsb or kelvin", name)
		}
		if raw.Kelvin != nil {
			spec.Kelvin = *raw.Kelvin
		}
		cfg.Colors[name] = spec
	}
	return nil
}

func decodeLevels(raws map[string]int, cfg *Config) error {
	original, names, err := lowercaseKeys("level", raws)
	if err != nil {
		return err
	}
	for _, name := range names {
		cfg.Levels[name] = raws[original[name]]
	}
	return nil
}
