package main

import (
	"strings"
	"text/tabwriter"

	"encoding/json"
	"fmt"
	"github.com/emergingrobotics/powerctl/pkg/powerctl"
	"io"
)

const (
	formatText = "text"
	formatJSON = "json"
)

// printer is the single place command output is rendered. Commands hand it a
// text rendering and a JSON-able value; it picks one and honors --quiet.
// errorWriter receives what --quiet must not hide: the results that failed.
type printer struct {
	writer      io.Writer
	errorWriter io.Writer
	format      string
	quiet       bool
}

func newPrinter(writer, errorWriter io.Writer, format string, quiet bool) (*printer, error) {
	if format != formatText && format != formatJSON {
		return nil, fmt.Errorf("unknown output format %q (want text or json)", format)
	}
	return &printer{writer: writer, errorWriter: errorWriter, format: format, quiet: quiet}, nil
}

// Result prints the output of an action. --quiet suppresses it, because for
// an action only the exit code matters. text must end in a newline.
func (p *printer) Result(text string, value any) error {
	if p.quiet {
		return nil
	}
	return p.emit(text, value)
}

// Query prints the answer to a question, such as the version or a status.
// --quiet does not suppress it: asking and getting nothing back is useless.
func (p *printer) Query(text string, value any) error {
	return p.emit(text, value)
}

// Failures prints, under --quiet only, the results that did not succeed. The
// spec's "print nothing on success" must not turn into "print nothing", so
// they go to stderr where a script's stdout parsing never sees them.
func (p *printer) Failures(text string, value any) error {
	if !p.quiet {
		return nil
	}
	return p.emitTo(p.errorWriter, text, value)
}

func (p *printer) emit(text string, value any) error {
	return p.emitTo(p.writer, text, value)
}

func (p *printer) emitTo(destination io.Writer, text string, value any) error {
	if p.format == formatJSON {
		encoder := json.NewEncoder(destination)
		encoder.SetIndent("", "  ")
		return encoder.Encode(value)
	}
	_, err := io.WriteString(destination, text)
	return err
}

const statusPlanned = "planned"

// jsonState is the status payload of a JSON result.
type jsonState struct {
	On         bool     `json:"on"`
	Brightness *int     `json:"brightness,omitempty"`
	RGB        string   `json:"rgb,omitempty"`
	Kelvin     *int     `json:"kelvin,omitempty"`
	PowerW     *float64 `json:"power_w,omitempty"`
}

type jsonResult struct {
	Thing     string     `json:"thing"`
	Location  string     `json:"location"`
	Operation string     `json:"operation"`
	Status    string     `json:"status"`
	Error     string     `json:"error,omitempty"`
	State     *jsonState `json:"state,omitempty"`
}

type jsonReport struct {
	Results  []jsonResult `json:"results"`
	ExitCode int          `json:"exit_code"`
}

// report prints the outcome of an action; --quiet suppresses all of it but
// the results that failed or were refused.
func (p *printer) report(r powerctl.Report) error {
	if p.quiet {
		if r.ExitCode() == powerctl.ExitOK {
			return nil
		}
		text, value := renderReport(unsuccessfulResults(r))
		return p.Failures(text, value)
	}
	text, value := renderReport(r)
	return p.Result(text, value)
}

// unsuccessfulResults keeps the results that are not ok; ExitCode is unchanged
// by the filtering, because ok results never contribute to it.
func unsuccessfulResults(r powerctl.Report) powerctl.Report {
	var kept powerctl.Report
	for _, result := range r.Results {
		if result.Status != powerctl.StatusOK {
			kept.Results = append(kept.Results, result)
		}
	}
	return kept
}

// statusReport prints the outcome of a status query, which --quiet does not suppress.
func (p *printer) statusReport(r powerctl.Report) error {
	text, value := renderReport(r)
	return p.Query(text, value)
}

// dryRun prints the operations a plan would run. It is not suppressed by
// --quiet, because printing them is the whole point of --dry-run.
func (p *printer) dryRun(plan *powerctl.Plan) error {
	var text strings.Builder
	writer := newColumnWriter(&text)
	value := jsonReport{Results: make([]jsonResult, len(plan.Operations))}
	for index, operation := range plan.Operations {
		description := operation.String()
		switch operation.Kind {
		case powerctl.OpSet:
			// A bare "on" with default_on is an OpSet too but reads as "on 50%".
			if plan.Action.Kind != powerctl.ActionOn {
				description = "set " + description
			}
		case powerctl.OpStatus:
			description = "read " + description
		}
		line := fmt.Sprintf("%s\twould %s\t%s", operation.Thing.Name, description, operation.Thing.Location)
		if operation.NeedsAuthorization {
			line += fmt.Sprintf("\tprotected (%s)", operation.Thing.Protect)
		}
		fmt.Fprintln(writer, line)
		value.Results[index] = jsonResult{
			Thing:     operation.Thing.Name,
			Location:  operation.Thing.Location,
			Operation: operation.String(),
			Status:    statusPlanned,
		}
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	return p.Query(text.String(), value)
}

func newColumnWriter(destination io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(destination, 0, 0, columnPadding, ' ', 0)
}

const columnPadding = 2

func renderReport(r powerctl.Report) (string, jsonReport) {
	var text strings.Builder
	writer := newColumnWriter(&text)
	value := jsonReport{Results: make([]jsonResult, len(r.Results)), ExitCode: r.ExitCode()}
	for index, result := range r.Results {
		line := fmt.Sprintf("%s\t%s\t%s", result.Thing, resultDetail(result), result.Location)
		entry := jsonResult{
			Thing:     result.Thing,
			Location:  result.Location,
			Operation: result.Operation,
			Status:    string(result.Status),
		}
		if result.Status != powerctl.StatusOK {
			message := strings.ReplaceAll(fmt.Sprint(result.Err), "\n", "; ")
			line += fmt.Sprintf("\t%s: %s", result.Status, message)
			entry.Error = message
		}
		if result.State != nil {
			entry.State = toJSONState(*result.State)
		}
		fmt.Fprintln(writer, line)
		value.Results[index] = entry
	}
	// A tabwriter over a strings.Builder cannot fail to write.
	if err := writer.Flush(); err != nil {
		panic(err)
	}
	return text.String(), value
}

func resultDetail(result powerctl.Result) string {
	if result.State != nil {
		return describeState(*result.State)
	}
	return result.Operation
}

func describeState(state powerctl.State) string {
	words := []string{"off"}
	if state.On {
		words[0] = "on"
	}
	if state.Brightness != nil {
		words = append(words, fmt.Sprintf("%d%%", *state.Brightness))
	}
	if state.Color != nil {
		words = append(words, state.Color.Hex())
	}
	if state.Kelvin != nil {
		words = append(words, fmt.Sprintf("%dK", *state.Kelvin))
	}
	if state.PowerW != nil {
		words = append(words, fmt.Sprintf("%.1fW", *state.PowerW))
	}
	return strings.Join(words, " ")
}

func toJSONState(state powerctl.State) *jsonState {
	converted := &jsonState{On: state.On, Brightness: state.Brightness, Kelvin: state.Kelvin, PowerW: state.PowerW}
	if state.Color != nil {
		converted.RGB = state.Color.Hex()
	}
	return converted
}
