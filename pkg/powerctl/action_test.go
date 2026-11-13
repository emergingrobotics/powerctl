package powerctl

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func intPtr(value int) *int { return &value }

func TestParseActionWords(t *testing.T) {
	cases := []struct {
		name    string
		words   []string
		want    Action
		wantErr bool
	}{
		{name: "nil", words: nil, want: Action{Kind: ActionStatus}},
		{name: "empty", words: []string{}, want: Action{Kind: ActionStatus}},
		{name: "on upper", words: []string{"ON"}, want: Action{Kind: ActionOn}},
		{name: "off", words: []string{"off"}, want: Action{Kind: ActionOff}},
		{name: "toggle", words: []string{"toggle"}, want: Action{Kind: ActionToggle}},
		{name: "status", words: []string{"status"}, want: Action{Kind: ActionStatus}},
		{name: "cycle", words: []string{"cycle"}, want: Action{Kind: ActionCycle}},
		{name: "cycle duration", words: []string{"cycle", "10s"}, want: Action{Kind: ActionCycle, OffFor: 10 * time.Second}},
		{name: "cycle zero", words: []string{"cycle", "0s"}, wantErr: true},
		{name: "cycle bad", words: []string{"cycle", "x"}, wantErr: true},
		{name: "brightness", words: []string{"brightness", "half"}, want: Action{Kind: ActionSet, Level: "half"}},
		{name: "color", words: []string{"color", "warm"}, want: Action{Kind: ActionSet, Color: "warm"}},
		{name: "shorthand", words: []string{"30%", "warm"}, want: Action{Kind: ActionSet, Values: []string{"30%", "warm"}}},
		{name: "single value", words: []string{"half"}, want: Action{Kind: ActionSet, Values: []string{"half"}}},
		{name: "on extra", words: []string{"on", "extra"}, wantErr: true},
		{name: "three words", words: []string{"a", "b", "c"}, wantErr: true},
		{name: "brightness alone", words: []string{"brightness"}, wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := ParseActionWords(testCase.words)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("got %+v, want %+v", got, testCase.want)
			}
		})
	}
}

func TestResolveSet(t *testing.T) {
	vocabulary := Vocabulary{
		Colors: map[string]Color{"warm": {Kelvin: intPtr(2700)}},
		Levels: map[string]int{"half": 50},
	}
	setOf := func(values ...string) Action { return Action{Kind: ActionSet, Values: values} }

	t.Run("level and color", func(t *testing.T) {
		setting, err := vocabulary.ResolveSet(setOf("30%", "warm"))
		if err != nil {
			t.Fatal(err)
		}
		if *setting.Level != (Level{Percent: 30}) || *setting.Color.Kelvin != 2700 {
			t.Fatalf("got %+v", setting)
		}
	})
	t.Run("either order", func(t *testing.T) {
		setting, err := vocabulary.ResolveSet(setOf("warm", "half"))
		if err != nil {
			t.Fatal(err)
		}
		if *setting.Level != (Level{Percent: 50}) || *setting.Color.Kelvin != 2700 {
			t.Fatalf("got %+v", setting)
		}
	})
	t.Run("level only", func(t *testing.T) {
		setting, err := vocabulary.ResolveSet(setOf("half"))
		if err != nil {
			t.Fatal(err)
		}
		if setting.Level == nil || setting.Color != nil {
			t.Fatalf("got %+v", setting)
		}
	})
	t.Run("color only", func(t *testing.T) {
		setting, err := vocabulary.ResolveSet(setOf("#ff0000"))
		if err != nil {
			t.Fatal(err)
		}
		if setting.Level != nil || setting.Color == nil || setting.Color.RGB.Hex() != "#ff0000" {
			t.Fatalf("got %+v", setting)
		}
	})
	t.Run("two levels", func(t *testing.T) {
		_, err := vocabulary.ResolveSet(setOf("half", "40%"))
		if err == nil || !strings.Contains(err.Error(), "two levels") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("two colors", func(t *testing.T) {
		_, err := vocabulary.ResolveSet(setOf("warm", "#ff0000"))
		if err == nil || !strings.Contains(err.Error(), "two colors") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("unknown word", func(t *testing.T) {
		_, err := vocabulary.ResolveSet(setOf("warm", "red-ish"))
		if err == nil || !strings.Contains(err.Error(), "red-ish") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("explicit level word", func(t *testing.T) {
		setting, err := vocabulary.ResolveSet(Set(WithLevel("half")))
		if err != nil {
			t.Fatal(err)
		}
		if *setting.Level != (Level{Percent: 50}) || setting.Color != nil {
			t.Fatalf("got %+v", setting)
		}
	})
	t.Run("explicit color word", func(t *testing.T) {
		setting, err := vocabulary.ResolveSet(Set(WithColor("warm")))
		if err != nil {
			t.Fatal(err)
		}
		if setting.Level != nil || *setting.Color.Kelvin != 2700 {
			t.Fatalf("got %+v", setting)
		}
	})
	t.Run("explicit color word is not a level", func(t *testing.T) {
		if _, err := vocabulary.ResolveSet(Set(WithColor("half"))); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("empty set", func(t *testing.T) {
		if _, err := vocabulary.ResolveSet(Set()); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestActionString(t *testing.T) {
	cases := []struct {
		action Action
		want   string
	}{
		{Off(), "off"},
		{On(), "on"},
		{Toggle(), "toggle"},
		{Status(), "status"},
		{Cycle(10 * time.Second), "cycle 10s"},
		{Cycle(0), "cycle"},
		{Set(WithLevel("30%"), WithColor("warm")), "30% warm"},
		{Action{Kind: ActionSet, Values: []string{"30%", "warm"}}, "30% warm"},
	}
	for _, testCase := range cases {
		if got := testCase.action.String(); got != testCase.want {
			t.Errorf("got %q, want %q", got, testCase.want)
		}
	}
}
