package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestConfigCheckCLI(t *testing.T) {
	t.Run("all ok", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		stdout, _, code := runForTest(t, env, "config", "check")
		requireEqual(t, code, 0)
		requireSqueezedContains(t, stdout, "tswitch1 ok", "tswitch16 ok", "shelly-dgx2 ok")
		if strings.Contains(stdout, "failed") {
			t.Errorf("unexpected failure:\n%s", stdout)
		}
	})

	t.Run("failure exits 2 and prints the error", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		recorder.Fail("tswitch1", "3", errBoom)
		stdout, _, code := runForTest(t, env, "-q", "config", "check")
		requireEqual(t, code, 2)
		requireSqueezedContains(t, stdout, "tswitch1 failed:", "boom", "tswitch16 ok")
	})

	t.Run("unset credential names the variable", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "", "")
		env.LookupEnv = func(string) (string, bool) { return "", false }
		stdout, _, code := runForTest(t, env, "config", "check")
		requireEqual(t, code, 2)
		requireSqueezedContains(t, stdout, "tswitch16 failed:", "PCTL_TEST_UNSET")
	})

	t.Run("json", func(t *testing.T) {
		env, recorder := fakeEnvironment(t, "", "")
		recorder.Fail("tswitch1", "3", errBoom)
		stdout, _, code := runForTest(t, env, "-o", "json", "config", "check")
		requireEqual(t, code, 2)
		var results []jsonCheckResult
		if err := json.Unmarshal([]byte(stdout), &results); err != nil {
			t.Fatal(err)
		}
		for _, result := range results {
			switch result.Controller {
			case "tswitch1":
				requireEqual(t, result.Status, "failed")
				requireContains(t, result.Error, "boom")
				requireEqual(t, strings.Join(result.Channels, ","), "2,3")
			case "tswitch16":
				requireEqual(t, result.Status, "ok")
				requireEqual(t, result.Error, "")
			}
		}
	})

	t.Run("bad config is a usage error", func(t *testing.T) {
		env, _ := fakeEnvironment(t, "version: 1\nbogus: true\n", "version: 1\n")
		_, _, code := runForTest(t, env, "config", "check")
		requireEqual(t, code, 1)
	})
}
