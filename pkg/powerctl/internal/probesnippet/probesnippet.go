// Package probesnippet renders the YAML controllers: block that every driver's
// Probe returns, so the shape stays identical across drivers.
package probesnippet

import (
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// ControllerKey is the placeholder controller name the user renames.
	ControllerKey = "changeme"

	PasswordPlaceholder = "CHANGEME_PASSWORD"
	UsernamePlaceholder = "CHANGEME_USER"
)

// Field is one preformatted "key: value" line of the controller entry.
type Field struct {
	line string
}

// Scalar quotes the value only when YAML needs it, which matters for
// addresses such as an IPv6 literal that would otherwise parse as a list.
func Scalar(key, value string) Field {
	rendered, err := yaml.Marshal(value)
	if err != nil {
		panic("probesnippet: marshal string: " + err.Error())
	}
	return Field{line: key + ": " + strings.TrimSpace(string(rendered))}
}

// Raw writes yamlValue as is, for values such as flow lists and integers
// that the caller already knows are safe.
func Raw(key, yamlValue string) Field {
	return Field{line: key + ": " + yamlValue}
}

// Controller renders a controllers: block holding one entry. The type and
// address always come first, matching the spec's example.
func Controller(typeName, address string, fields ...Field) string {
	var snippet strings.Builder
	snippet.WriteString("controllers:\n  " + ControllerKey + ":\n")
	for _, field := range append([]Field{Scalar("type", typeName), Scalar("address", address)}, fields...) {
		snippet.WriteString("    " + field.line + "\n")
	}
	return snippet.String()
}
