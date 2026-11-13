package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// confirm writes prompt to stderr, so that stdout stays clean for scripts,
// and reads one line from stdin. Only y or yes, in any case, accepts.
func confirm(env Environment, prompt string) (bool, error) {
	if _, err := io.WriteString(env.Stderr, prompt); err != nil {
		return false, err
	}
	line, err := bufio.NewReader(env.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read confirmation: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}
