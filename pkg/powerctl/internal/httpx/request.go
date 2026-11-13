package httpx

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// MaxResponseBytes bounds how much of a device response is read; the real
// payloads are well under a kilobyte.
const MaxResponseBytes = 1 << 20

// StatusError carries the HTTP status so callers can treat specific codes,
// such as a missing meter, as data rather than failure.
type StatusError struct {
	Owner   string
	Subject string
	Code    int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s: %s returned HTTP %d", e.Owner, e.Subject, e.Code)
}

// Call describes one device request. Owner and Subject only shape error
// messages: Owner names the device, Subject the operation.
type Call struct {
	Client  *http.Client
	Request *http.Request
	Owner   string
	Subject string

	// SanitizeTransportError replaces the default "owner: err" wrapping of a
	// transport failure, for callers whose URL carries credentials.
	SanitizeTransportError func(error) error

	// Target receives the JSON body. Nil means the body is not read.
	Target any
}

// Do sends the request, requires a 2xx status and decodes at most
// MaxResponseBytes of JSON into Target.
func (call Call) Do() error {
	response, err := call.Client.Do(call.Request)
	if err != nil {
		if call.SanitizeTransportError != nil {
			return call.SanitizeTransportError(err)
		}
		return fmt.Errorf("%s: %w", call.Owner, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return &StatusError{Owner: call.Owner, Subject: call.Subject, Code: response.StatusCode}
	}
	if call.Target == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, MaxResponseBytes)).Decode(call.Target); err != nil {
		return fmt.Errorf("%s: decode %s response: %w", call.Owner, call.Subject, err)
	}
	return nil
}
