package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

// confirm writes prompt to stderr, so that stdout stays clean for scripts,
// and reads one line from stdin. Only y or yes, in any case, accepts. A read
// from stdin cannot be interrupted, so it runs in its own goroutine and
// cancelling ctx (Ctrl-C) abandons it; the process is about to exit anyway.
func confirm(ctx context.Context, env Environment, prompt string) (bool, error) {
	if _, err := io.WriteString(env.Stderr, prompt); err != nil {
		return false, err
	}
	type answer struct {
		line string
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(env.Stdin).ReadString('\n')
		answers <- answer{line, err}
	}()
	var reply answer
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case reply = <-answers:
	}
	if reply.err != nil && !errors.Is(reply.err, io.EOF) {
		return false, fmt.Errorf("read confirmation: %w", reply.err)
	}
	switch strings.ToLower(strings.TrimSpace(reply.line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}
