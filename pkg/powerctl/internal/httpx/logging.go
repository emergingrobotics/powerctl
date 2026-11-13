package httpx

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const redactedValue = "REDACTED"

// RedactedQueryParameters are query keys whose values never reach a log,
// because some controllers take credentials in the URL.
var RedactedQueryParameters = []string{"password", "user"}

type loggingTransport struct {
	base   http.RoundTripper
	logger *slog.Logger
}

// NewLoggingTransport logs each request at Info level. Headers are never
// logged, so Authorization cannot leak.
func NewLoggingTransport(base http.RoundTripper, logger *slog.Logger) http.RoundTripper {
	if base == nil {
		panic("httpx: NewLoggingTransport requires a base transport")
	}
	if logger == nil {
		panic("httpx: NewLoggingTransport requires a logger")
	}
	return &loggingTransport{base: base, logger: logger}
}

func (transport *loggingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	started := time.Now()
	response, err := transport.base.RoundTrip(request)
	attributes := []any{
		slog.String("method", request.Method),
		slog.String("url", redactURL(request.URL)),
		slog.Duration("duration", time.Since(started)),
	}
	if err != nil {
		attributes = append(attributes, slog.String("error", err.Error()))
	} else {
		attributes = append(attributes, slog.Int("status", response.StatusCode))
	}
	transport.logger.Info("http request", attributes...)
	return response, err
}

// redactURL edits the raw query in place so the remaining parameters keep
// their original order and escaping, and drops any userinfo.
func redactURL(original *url.URL) string {
	redacted := *original
	redacted.User = nil
	if redacted.RawQuery == "" {
		return redacted.String()
	}
	pairs := strings.Split(redacted.RawQuery, "&")
	for index, pair := range pairs {
		key, _, _ := strings.Cut(pair, "=")
		decodedKey, err := url.QueryUnescape(key)
		if err != nil {
			decodedKey = key
		}
		for _, secret := range RedactedQueryParameters {
			if strings.EqualFold(decodedKey, secret) {
				pairs[index] = key + "=" + redactedValue
			}
		}
	}
	redacted.RawQuery = strings.Join(pairs, "&")
	return redacted.String()
}
