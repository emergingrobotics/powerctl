// Package config holds the structural schema of the powerctl configuration
// files. It performs no semantic validation; that happens in powerctl.New.
package config

import "time"

// DefaultTimeout is the per-operation timeout when the config sets none.
const DefaultTimeout = 5 * time.Second

// ProtectMode controls whether destructive actions on a thing need consent.
type ProtectMode string

const (
	ProtectNever   ProtectMode = "never"
	ProtectConfirm ProtectMode = "confirm"
	ProtectForce   ProtectMode = "force"
)

// Config is the decoded main configuration. Groups and Paths are filled in
// by the groups loader.
type Config struct {
	Version     int
	GroupsFile  string
	Defaults    Defaults
	Controllers map[string]ControllerSpec
	Things      map[string]Thing
	Groups      map[string]Group
	Colors      map[string]ColorSpec
	Levels      map[string]int
	Paths       Paths
}

// Defaults are the values applied to things and operations that set none.
type Defaults struct {
	Timeout    time.Duration
	Transition time.Duration
	Protect    ProtectMode
}

// ControllerSpec describes one device that serves one or more channels.
type ControllerSpec struct {
	Name         string
	Type         string
	Address      string
	Generation   string
	UsernameEnv  string
	PasswordEnv  string
	URLScheme    string
	Capabilities []string
	Inline       bool
}

// Thing is a named controllable endpoint: a controller plus a channel.
type Thing struct {
	Name        string
	Description string
	Controller  string
	Channel     string
	Aliases     []string
	Protect     ProtectMode
	DefaultOn   *DefaultOn
}

// DefaultOn is the state applied by a bare "on".
type DefaultOn struct {
	Level string
	Color string
}

// ColorSpec holds exactly one of RGB, HSB or Kelvin.
type ColorSpec struct {
	RGB    string
	HSB    string
	Kelvin int
}

// Group is defined by the groups loader.
type Group struct{}

// Paths records which files were loaded. It is filled by the groups loader.
type Paths struct{}
