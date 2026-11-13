package httpx

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"net/http"
	"strings"
)

const (
	cnonceByteCount = 16
	firstNonceCount = "00000001"
	digestScheme    = "digest"
)

// DigestTransport answers an RFC 7616 digest challenge (MD5 or SHA-256,
// qop=auth) by retrying the request once with credentials. A second 401 is
// returned to the caller rather than retried.
type DigestTransport struct {
	Base               http.RoundTripper
	Username, Password string

	// newCnonce replaces the random client nonce, so a test can reproduce
	// the RFC 7616 worked example exactly.
	newCnonce func() (string, error)
}

func randomCnonce() (string, error) {
	cnonceBytes := make([]byte, cnonceByteCount)
	if _, err := rand.Read(cnonceBytes); err != nil {
		return "", fmt.Errorf("digest: generate cnonce: %w", err)
	}
	return hex.EncodeToString(cnonceBytes), nil
}

func (transport *DigestTransport) base() http.RoundTripper {
	if transport.Base == nil {
		return http.DefaultTransport
	}
	return transport.Base
}

func (transport *DigestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Body != nil && request.Body != http.NoBody && request.GetBody == nil {
		panic("httpx: DigestTransport requires a request with no body or with GetBody set")
	}
	response, err := transport.base().RoundTrip(request)
	if err != nil || response.StatusCode != http.StatusUnauthorized {
		return response, err
	}
	challenge, found := digestChallenge(response.Header.Values("WWW-Authenticate"))
	if !found {
		return response, nil
	}

	// Every path below either retries or returns an error, so the challenge
	// body is released first; a RoundTripper must not fail holding a body.
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		_ = response.Body.Close()
		return nil, fmt.Errorf("digest retry: drain challenge body: %w", err)
	}
	if err := response.Body.Close(); err != nil {
		return nil, fmt.Errorf("digest retry: close challenge body: %w", err)
	}

	retry := request.Clone(request.Context())
	if request.GetBody != nil {
		retry.Body, err = request.GetBody()
		if err != nil {
			return nil, fmt.Errorf("digest retry: rewind body: %w", err)
		}
	}
	authorization, err := transport.authorization(retry, challenge)
	if err != nil {
		return nil, err
	}
	retry.Header.Set("Authorization", authorization)
	return transport.base().RoundTrip(retry)
}

func (transport *DigestTransport) authorization(request *http.Request, challenge map[string]string) (string, error) {
	algorithm := challenge["algorithm"]
	var newHash func() hash.Hash
	switch strings.ToUpper(algorithm) {
	case "", "MD5":
		newHash = md5.New
		if algorithm == "" {
			algorithm = "MD5"
		}
	case "SHA-256":
		newHash = sha256.New
	default:
		return "", fmt.Errorf("digest: unsupported algorithm %q", algorithm)
	}
	if !offersAuthQuality(challenge["qop"]) {
		return "", fmt.Errorf("digest: server does not offer qop=auth (qop=%q)", challenge["qop"])
	}

	newCnonce := transport.newCnonce
	if newCnonce == nil {
		newCnonce = randomCnonce
	}
	cnonce, err := newCnonce()
	if err != nil {
		return "", err
	}
	uri := request.URL.RequestURI()
	digest := func(text string) string {
		hasher := newHash()
		hasher.Write([]byte(text))
		return hex.EncodeToString(hasher.Sum(nil))
	}
	ha1 := digest(transport.Username + ":" + challenge["realm"] + ":" + transport.Password)
	ha2 := digest(request.Method + ":" + uri)
	response := digest(strings.Join([]string{ha1, challenge["nonce"], firstNonceCount, cnonce, "auth", ha2}, ":"))

	fields := []string{
		quoted("username", transport.Username),
		quoted("realm", challenge["realm"]),
		quoted("nonce", challenge["nonce"]),
		quoted("uri", uri),
		"algorithm=" + algorithm,
		"qop=auth",
		"nc=" + firstNonceCount,
		quoted("cnonce", cnonce),
		quoted("response", response),
	}
	if opaque, present := challenge["opaque"]; present {
		fields = append(fields, quoted("opaque", opaque))
	}
	return "Digest " + strings.Join(fields, ", "), nil
}

func quoted(key, value string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value)
	return key + `="` + escaped + `"`
}

func offersAuthQuality(qop string) bool {
	for _, option := range strings.Split(qop, ",") {
		if strings.TrimSpace(option) == "auth" {
			return true
		}
	}
	return false
}

// digestChallenge returns the parameters of the first Digest challenge, with
// lowercased keys.
func digestChallenge(headers []string) (map[string]string, bool) {
	for _, header := range headers {
		scheme, parameters, _ := strings.Cut(strings.TrimSpace(header), " ")
		if strings.ToLower(scheme) == digestScheme {
			return parseParameters(parameters), true
		}
	}
	return nil, false
}

// parseParameters reads key=value pairs where values are tokens or quoted
// strings that may contain commas and escaped quotes.
func parseParameters(text string) map[string]string {
	parameters := map[string]string{}
	for {
		text = strings.TrimLeft(text, ", \t")
		key, rest, found := strings.Cut(text, "=")
		if !found {
			return parameters
		}
		key = strings.ToLower(strings.TrimSpace(key))
		var value strings.Builder
		if strings.HasPrefix(rest, `"`) {
			rest = rest[1:]
			index := 0
			for index < len(rest) && rest[index] != '"' {
				if rest[index] == '\\' && index+1 < len(rest) {
					index++
				}
				value.WriteByte(rest[index])
				index++
			}
			if index < len(rest) {
				index++
			}
			rest = rest[index:]
		} else {
			token, remainder, _ := strings.Cut(rest, ",")
			value.WriteString(strings.TrimSpace(token))
			rest = remainder
		}
		parameters[key] = value.String()
		text = rest
	}
}
