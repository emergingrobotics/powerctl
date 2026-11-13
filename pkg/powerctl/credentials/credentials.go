// Package credentials resolves device credentials from environment variables
// named in config. Secret values are never stored in the struct or in errors,
// so formatting a Credentials cannot leak them.
package credentials

import (
	"fmt"
	"sort"
)

// LookupFunc reports the value of a named variable and whether it is present,
// matching os.LookupEnv.
type LookupFunc func(name string) (string, bool)

// Credentials holds the variable names, and resolves values on each call so a
// missing variable only fails the device that actually needs it.
type Credentials struct {
	usernameVariable string
	passwordVariable string
	lookup           LookupFunc
}

// UnsetError names the variable only, never a value.
type UnsetError struct {
	Variable string
}

func (e UnsetError) Error() string {
	return fmt.Sprintf("environment variable %q named in config is unset or empty", e.Variable)
}

// New panics on a nil lookup because that is a programming error, not a
// runtime condition.
func New(usernameEnv, passwordEnv string, lookup LookupFunc) Credentials {
	if lookup == nil {
		panic("credentials: lookup must not be nil")
	}
	return Credentials{usernameVariable: usernameEnv, passwordVariable: passwordEnv, lookup: lookup}
}

func (c Credentials) Username() (value string, configured bool, err error) {
	return c.resolve(c.usernameVariable)
}

func (c Credentials) Password() (value string, configured bool, err error) {
	return c.resolve(c.passwordVariable)
}

// Unset returns the sorted, de-duplicated named variables that are unset or empty.
func (c Credentials) Unset() []string {
	unset := []string{}
	for _, variable := range []string{c.usernameVariable, c.passwordVariable} {
		if _, configured, err := c.resolve(variable); configured && err != nil {
			unset = append(unset, variable)
		}
	}
	sort.Strings(unset)
	if len(unset) == 2 && unset[0] == unset[1] {
		unset = unset[:1]
	}
	return unset
}

func (c Credentials) resolve(variable string) (string, bool, error) {
	if variable == "" {
		return "", false, nil
	}
	value, present := c.lookup(variable)
	if !present || value == "" {
		return "", true, UnsetError{Variable: variable}
	}
	return value, true, nil
}
