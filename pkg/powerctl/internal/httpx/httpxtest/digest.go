// Package httpxtest holds test-side counterparts of the httpx transports.
package httpxtest

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"net/http"
	"strings"
)

const (
	testRealm  = "powerctl-test"
	testNonce  = "dcd98b7102dd2f0e8b11d0f600bfb0c093"
	testOpaque = "5ccc069c403ebaf9f0171e9517f40e41"
)

// DigestHandler is an RFC 7616 verifier with qop=auth. Requests that fail
// verification get a fresh 401 challenge; others reach next.
func DigestHandler(username, password, algorithm string, next http.Handler) http.Handler {
	var newHash func() hash.Hash
	switch algorithm {
	case "MD5":
		newHash = md5.New
	case "SHA-256":
		newHash = sha256.New
	default:
		panic(fmt.Sprintf("httpxtest: unsupported algorithm %q", algorithm))
	}
	digest := func(text string) string {
		hasher := newHash()
		hasher.Write([]byte(text))
		return hex.EncodeToString(hasher.Sum(nil))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if verified(r, username, password, algorithm, digest) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(
			`Digest realm="%s", qop="auth", nonce="%s", opaque="%s", algorithm=%s`,
			testRealm, testNonce, testOpaque, algorithm))
		w.WriteHeader(http.StatusUnauthorized)
	})
}

func verified(r *http.Request, username, password, algorithm string, digest func(string) string) bool {
	header, found := strings.CutPrefix(r.Header.Get("Authorization"), "Digest ")
	if !found {
		return false
	}
	fields := map[string]string{}
	for _, part := range strings.Split(header, ", ") {
		key, value, _ := strings.Cut(part, "=")
		fields[key] = strings.Trim(value, `"`)
	}
	if fields["username"] != username || fields["realm"] != testRealm || fields["nonce"] != testNonce ||
		fields["opaque"] != testOpaque || fields["qop"] != "auth" || fields["algorithm"] != algorithm ||
		fields["uri"] != r.URL.RequestURI() {
		return false
	}
	ha1 := digest(username + ":" + testRealm + ":" + password)
	ha2 := digest(r.Method + ":" + fields["uri"])
	expected := digest(strings.Join([]string{ha1, testNonce, fields["nc"], fields["cnonce"], "auth", ha2}, ":"))
	return fields["response"] == expected
}
