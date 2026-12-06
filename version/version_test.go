package version

import (
	"regexp"
	"testing"
)

func TestVersionIsPlainSemver(t *testing.T) {
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(Version) {
		t.Fatalf("Version %q must be X.Y.Z with no v prefix or whitespace (it must match the release tag vX.Y.Z and be a valid Debian version)", Version)
	}
}
