package powerctl

import "testing"

func TestLevelString(t *testing.T) {
	cases := []struct {
		level Level
		want  string
	}{
		{Level{40, false}, "40%"},
		{Level{10, true}, "+10%"},
		{Level{-10, true}, "-10%"},
	}
	for _, testCase := range cases {
		if got := testCase.level.String(); got != testCase.want {
			t.Errorf("Level%v.String() = %q, want %q", testCase.level, got, testCase.want)
		}
	}
}

func TestRGBHex(t *testing.T) {
	if got := (RGB{255, 0, 10}).Hex(); got != "#ff000a" {
		t.Errorf("got %q", got)
	}
}
