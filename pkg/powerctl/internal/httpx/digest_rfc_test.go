package httpx

import (
	"net/http"
	"strings"
	"testing"
)

// TestDigestRFC7616Example checks the computed response against the worked
// example in RFC 7616 section 3.9.1, which fixes the client nonce.
func TestDigestRFC7616Example(t *testing.T) {
	const (
		username = "Mufasa"
		password = "Circle of Life"
		cnonce   = "f2/wE4q74E6zIJEtWaHKaf5wv/H5QzzpXusqGemxURZJ"
	)
	challenge := map[string]string{
		"realm":  "http-auth@example.org",
		"qop":    "auth, auth-int",
		"nonce":  "7ypf/xlj9XXwfDPEoM4URrv/xwf94BcCAzFZH4GiTo0v",
		"opaque": "FQhe/qaU925kfnzjCev0ciny7QMkPqMAFRtzCUYo5tdS",
	}
	for algorithm, wantResponse := range map[string]string{
		"MD5":     "8ca523f5e9506fed4657c9700eebdbec",
		"SHA-256": "753927fa0e85d155564e2e272a28d1802ca10daf4496794697cf8db5856cb6c1",
	} {
		t.Run(algorithm, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodGet, "http://www.example.org/dir/index.html", nil)
			if err != nil {
				t.Fatal(err)
			}
			transport := &DigestTransport{
				Username:  username,
				Password:  password,
				newCnonce: func() (string, error) { return cnonce, nil },
			}
			challenge["algorithm"] = algorithm
			header, err := transport.authorization(request, challenge)
			if err != nil {
				t.Fatal(err)
			}
			scheme, parameters, _ := strings.Cut(header, " ")
			if scheme != "Digest" {
				t.Fatalf("header = %q, want a Digest authorization", header)
			}
			fields := parseParameters(parameters)
			want := map[string]string{
				"username": username, "realm": challenge["realm"], "nonce": challenge["nonce"],
				"uri": "/dir/index.html", "algorithm": algorithm, "qop": "auth", "nc": "00000001",
				"cnonce": cnonce, "response": wantResponse, "opaque": challenge["opaque"],
			}
			for key, value := range want {
				if fields[key] != value {
					t.Errorf("%s = %q, want %q", key, fields[key], value)
				}
			}
		})
	}
}
