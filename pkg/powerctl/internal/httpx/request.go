package httpx

import (
	"encoding/json"
	"errors"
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

// DecodeError means the device answered 2xx with a body that is not the
// expected JSON.
type DecodeError struct {
	Owner   string
	Subject string
	Err     error
}

func (e *DecodeError) Error() string {
	return fmt.Sprintf("%s: decode %s response: %v", e.Owner, e.Subject, e.Err)
}

func (e *DecodeError) Unwrap() error { return e.Err }

// IsForeignResponse reports whether a host answered but not the way a device
// speaking this protocol would: an HTTP error status or a non-JSON body. It is
// false for transport failures, which say nothing about what the host is.
func IsForeignResponse(err error) bool {
	var status *StatusError
	var decode *DecodeError
	return errors.As(err, &status) || errors.As(err, &decode)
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
		return &DecodeError{Owner: call.Owner, Subject: call.Subject, Err: err}
	}
	return nil
}
