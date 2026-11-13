package credentials

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func testLookup() LookupFunc {
	values := map[string]string{"P": "secret", "EMPTY": ""}
	return func(name string) (string, bool) {
		value, present := values[name]
		return value, present
	}
}

func requireUnset(t *testing.T, err error, variable string) {
	t.Helper()
	var unset UnsetError
	if !errors.As(err, &unset) {
		t.Fatalf("error %v is not an UnsetError", err)
	}
	if unset.Variable != variable {
		t.Fatalf("Variable = %q, want %q", unset.Variable, variable)
	}
}

func TestPasswordSetUsernameUnconfigured(t *testing.T) {
	c := New("", "P", testLookup())
	password, configured, err := c.Password()
	if password != "secret" || !configured || err != nil {
		t.Fatalf("Password() = %q, %v, %v", password, configured, err)
	}
	username, configured, err := c.Username()
	if username != "" || configured || err != nil {
		t.Fatalf("Username() = %q, %v, %v", username, configured, err)
	}
}

func TestMissingVariablesReportUnsetError(t *testing.T) {
	c := New("U", "MISSING", testLookup())
	_, configured, err := c.Password()
	if !configured {
		t.Fatal("Password() configured = false, want true")
	}
	requireUnset(t, err, "MISSING")
	_, configured, err = c.Username()
	if !configured {
		t.Fatal("Username() configured = false, want true")
	}
	requireUnset(t, err, "U")
}

func TestEmptyVariableIsUnset(t *testing.T) {
	_, _, err := New("", "EMPTY", testLookup()).Password()
	requireUnset(t, err, "EMPTY")
}

func TestUnsetIsSorted(t *testing.T) {
	got := New("U", "MISSING", testLookup()).Unset()
	if want := []string{"MISSING", "U"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Unset() = %v, want %v", got, want)
	}
}

func TestUnsetExcludesSetAndUnconfigured(t *testing.T) {
	if got := New("", "P", testLookup()).Unset(); len(got) != 0 {
		t.Fatalf("Unset() = %v, want empty", got)
	}
}

func TestUnsetDeduplicatesSharedVariable(t *testing.T) {
	got := New("X", "X", testLookup()).Unset()
	if want := []string{"X"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Unset() = %v, want %v", got, want)
	}
}

func TestNothingConfigured(t *testing.T) {
	c := New("", "", testLookup())
	if _, configured, err := c.Username(); configured || err != nil {
		t.Fatalf("Username() configured=%v err=%v", configured, err)
	}
	if _, configured, err := c.Password(); configured || err != nil {
		t.Fatalf("Password() configured=%v err=%v", configured, err)
	}
	if got := c.Unset(); len(got) != 0 {
		t.Fatalf("Unset() = %v, want empty", got)
	}
}

func TestNilLookupPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("New with nil lookup did not panic")
		}
	}()
	New("", "", nil)
}

func TestUnsetErrorMessage(t *testing.T) {
	got := UnsetError{Variable: "X"}.Error()
	want := `environment variable "X" named in config is unset or empty`
	if got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
}

func TestFormattingNeverExposesSecret(t *testing.T) {
	c := New("", "P", testLookup())
	if _, _, err := c.Password(); err != nil {
		t.Fatal(err)
	}
	rendered := fmt.Sprintf("%v %+v %#v", c, c, c)
	if strings.Contains(rendered, "secret") {
		t.Fatalf("formatted credentials leak secret: %q", rendered)
	}
}
