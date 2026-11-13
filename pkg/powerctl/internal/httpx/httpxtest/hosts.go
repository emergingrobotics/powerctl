package httpxtest

import (
	"errors"
	"net/http"
	"sync"
)

// errNotSent stops every request at the transport, so a test can see the URL
// a driver built without any device answering.
var errNotSent = errors.New("httpxtest: request not sent")

// HostRecorder is an *http.Client transport that records each request's URL
// host and fails the request.
type HostRecorder struct {
	mutex sync.Mutex
	hosts []string
}

func (r *HostRecorder) RoundTrip(request *http.Request) (*http.Response, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.hosts = append(r.hosts, request.URL.Host)
	return nil, errNotSent
}

// Hosts returns the recorded URL hosts in request order.
func (r *HostRecorder) Hosts() []string {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return append([]string(nil), r.hosts...)
}
