package httpx_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx"
	"github.com/emergingrobotics/powerctl/pkg/powerctl/internal/httpx/httpxtest"
)

func countingServer(handler http.Handler) (*httptest.Server, *atomic.Int32) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		handler.ServeHTTP(w, r)
	}))
	return server, &requests
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
}

func TestDigest(t *testing.T) {
	for _, algorithm := range []string{"MD5", "SHA-256"} {
		t.Run(algorithm, func(t *testing.T) {
			server, requests := countingServer(httpxtest.DigestHandler("admin", "pw", algorithm, okHandler()))
			defer server.Close()
			client := &http.Client{Transport: &httpx.DigestTransport{Username: "admin", Password: "pw"}}
			response, err := client.Get(server.URL + "/rpc/Switch.Set?id=0&on=true")
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Errorf("status = %d, want 200", response.StatusCode)
			}
			if got := requests.Load(); got != 2 {
				t.Errorf("server saw %d requests, want 2", got)
			}
		})

		t.Run(algorithm+" wrong password", func(t *testing.T) {
			server, requests := countingServer(httpxtest.DigestHandler("admin", "pw", algorithm, okHandler()))
			defer server.Close()
			client := &http.Client{Transport: &httpx.DigestTransport{Username: "admin", Password: "wrong"}}
			response, err := client.Get(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", response.StatusCode)
			}
			if got := requests.Load(); got != 2 {
				t.Errorf("server saw %d requests, want exactly 2", got)
			}
		})
	}
}

func TestDigestNotRequired(t *testing.T) {
	server, requests := countingServer(okHandler())
	defer server.Close()
	client := &http.Client{Transport: &httpx.DigestTransport{Username: "admin", Password: "pw"}}
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if got := requests.Load(); got != 1 {
		t.Errorf("server saw %d requests, want 1", got)
	}
}

func TestDigestRetriesPostBodyViaGetBody(t *testing.T) {
	var lastBody atomic.Value
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buffer := make([]byte, 16)
		count, _ := r.Body.Read(buffer)
		lastBody.Store(string(buffer[:count]))
		w.WriteHeader(http.StatusOK)
	})
	server, _ := countingServer(httpxtest.DigestHandler("admin", "pw", "SHA-256", handler))
	defer server.Close()
	client := &http.Client{Transport: &httpx.DigestTransport{Username: "admin", Password: "pw"}}
	response, err := client.Post(server.URL, "text/plain", strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || lastBody.Load() != "payload" {
		t.Errorf("status=%d body=%v", response.StatusCode, lastBody.Load())
	}
}

type closeRecorder struct {
	io.Reader
	closed bool
}

func (body *closeRecorder) Close() error {
	body.closed = true
	return nil
}

type challengeTransport struct{ body *closeRecorder }

func (transport challengeTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusUnauthorized,
		Header:     http.Header{"Www-Authenticate": {`Digest realm="r", nonce="n", qop="auth", algorithm=SHA-512-256`}},
		Body:       transport.body,
	}, nil
}

func TestDigestClosesChallengeBodyOnUnsupportedAlgorithm(t *testing.T) {
	body := &closeRecorder{Reader: strings.NewReader("challenge")}
	digest := &httpx.DigestTransport{Base: challengeTransport{body: body}, Username: "admin", Password: "pw"}
	request, err := http.NewRequest(http.MethodGet, "http://example.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := digest.RoundTrip(request)
	if err == nil {
		t.Fatal("expected error for unsupported algorithm")
	}
	if response != nil {
		t.Error("response returned alongside error")
	}
	if !body.closed {
		t.Error("challenge body was not closed")
	}
}
