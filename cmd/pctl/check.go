package main

import (
	"context"
	"fmt"
	"strings"
)

const (
	checkStatusOK     = "ok"
	checkStatusFailed = "failed"
)

type jsonCheckResult struct {
	Controller string   `json:"controller"`
	Channels   []string `json:"channels"`
	Status     string   `json:"status"`
	Error      string   `json:"error,omitempty"`
}

// cmdConfigCheck reaches every controller in use. It is a query command, so
// its output is printed even under --quiet.
func (a *app) cmdConfigCheck(ctx context.Context) int {
	manager, err := a.loadManager()
	if err != nil {
		return reportError(a.env, err)
	}
	results := manager.Check(ctx)
	var text strings.Builder
	writer := newColumnWriter(&text)
	value := make([]jsonCheckResult, len(results))
	exitCode := ExitOK
	for index, result := range results {
		entry := jsonCheckResult{Controller: result.Controller, Channels: result.Channels, Status: checkStatusOK}
		line := checkStatusOK
		if result.Err != nil {
			exitCode = ExitFailure
			entry.Status = checkStatusFailed
			entry.Error = result.Err.Error()
			line = fmt.Sprintf("%s: %s", checkStatusFailed, result.Err)
		}
		fmt.Fprintf(writer, "%s\t%s\n", result.Controller, line)
		value[index] = entry
	}
	if code := a.printTable(writer, &text, value); code != ExitOK {
		return code
	}
	return exitCode
}
