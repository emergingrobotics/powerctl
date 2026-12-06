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
	// Timeout overrides Defaults.Timeout for this controller's operations;
	// zero means use the default.
	Timeout time.Duration
	Inline  bool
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

// Group is a named set of members with optional named action sequences.
type Group struct {
	Name        string
	Description string
	Members     []string
	Actions     map[string]GroupAction
}

// GroupAction is an ordered sequence of steps run by "pctl <group> <name>".
type GroupAction struct {
	Name  string
	Steps []Step
}

// Step applies Action to Target after waiting Delay.
type Step struct {
	Target      string
	Action      string
	Delay       time.Duration
	StopOnError bool
}

// Paths records which files were used. Groups is empty when no groups file
// was found.
type Paths struct {
	Config       string
	Groups       string
	SystemGroups string
}
