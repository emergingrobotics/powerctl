package main

import (
	"encoding/json"
	"fmt"
	"io"
)

const (
	formatText = "text"
	formatJSON = "json"
)

// printer is the single place command output is rendered. Commands hand it a
// text rendering and a JSON-able value; it picks one and honors --quiet.
type printer struct {
	writer io.Writer
	format string
	quiet  bool
}

func newPrinter(writer io.Writer, format string, quiet bool) (*printer, error) {
	if format != formatText && format != formatJSON {
		return nil, fmt.Errorf("unknown output format %q (want text or json)", format)
	}
	return &printer{writer: writer, format: format, quiet: quiet}, nil
}

// Result prints a successful command's output. text must end in a newline.
func (p *printer) Result(text string, value any) error {
	if p.quiet {
		return nil
	}
	if p.format == formatJSON {
		encoder := json.NewEncoder(p.writer)
		encoder.SetIndent("", "  ")
		return encoder.Encode(value)
	}
	_, err := io.WriteString(p.writer, text)
	return err
}
