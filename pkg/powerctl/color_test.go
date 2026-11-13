package powerctl

import (
	"strings"
	"testing"
)

func TestParseColor(t *testing.T) {
	red := RGB{R: 255}
	cases := []struct {
		in        string
		wantRGB   *RGB
		wantK     int
		wantError bool
	}{
		{"#ff0000", &red, 0, false},
		{"#F00", &red, 0, false},
		{"rgb(255,0,0)", &red, 0, false},
		{"rgb( 255 , 0 , 0 )", &red, 0, false},
		{"hsb(0,100,100)", &red, 0, false},
		{"2700K", nil, 2700, false},
		{"2700k", nil, 2700, false},
		{"999K", nil, 0, true},
		{"10001K", nil, 0, true},
		{"rgb(256,0,0)", nil, 0, true},
		{"hsb(361,0,0)", nil, 0, true},
		{"#ff00", nil, 0, true},
		{"red", nil, 0, true},
	}
	for _, testCase := range cases {
		got, err := ParseColor(testCase.in)
		if testCase.wantError {
			if err == nil {
				t.Errorf("ParseColor(%q): expected error, got %v", testCase.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseColor(%q): unexpected error %v", testCase.in, err)
			continue
		}
		if testCase.wantRGB != nil {
			if got.RGB == nil || *got.RGB != *testCase.wantRGB || got.Kelvin != nil {
				t.Errorf("ParseColor(%q) = %v, want rgb %v", testCase.in, got, *testCase.wantRGB)
			}
		} else if got.Kelvin == nil || *got.Kelvin != testCase.wantK || got.RGB != nil {
			t.Errorf("ParseColor(%q) = %v, want %dK", testCase.in, got, testCase.wantK)
		}
	}
}

func TestParseColorHSBSectors(t *testing.T) {
	cases := []struct {
		in   string
		want RGB
	}{
		{"hsb(120,100,100)", RGB{0, 255, 0}},
		{"hsb(240,100,100)", RGB{0, 0, 255}},
		{"hsb(60,100,100)", RGB{255, 255, 0}},
		{"hsb(180,100,100)", RGB{0, 255, 255}},
		{"hsb(300,100,100)", RGB{255, 0, 255}},
		{"hsb(360,100,100)", RGB{255, 0, 0}},
		{"HSB(0,0,50)", RGB{128, 128, 128}},
	}
	for _, testCase := range cases {
		got, err := ParseColor(testCase.in)
		if err != nil || got.RGB == nil || *got.RGB != testCase.want {
			t.Errorf("ParseColor(%q) = %v, %v; want %v", testCase.in, got, err, testCase.want)
		}
	}
}

func TestParseLevel(t *testing.T) {
	valid := []struct {
		in   string
		want Level
	}{
		{"40", Level{40, false}},
		{"40%", Level{40, false}},
		{"100", Level{100, false}},
		{"+10", Level{10, true}},
		{"-10%", Level{-10, true}},
	}
	for _, testCase := range valid {
		got, err := ParseLevel(testCase.in)
		if err != nil || got != testCase.want {
			t.Errorf("ParseLevel(%q) = %v, %v; want %v", testCase.in, got, err, testCase.want)
		}
	}
	for _, in := range []string{"0", "101", "+0", "-101", "half", ""} {
		if got, err := ParseLevel(in); err == nil {
			t.Errorf("ParseLevel(%q): expected error, got %v", in, got)
		}
	}
	if _, err := ParseLevel("0"); err == nil || !strings.Contains(err.Error(), "use off") {
		t.Errorf("ParseLevel(\"0\") error = %v, want message containing \"use off\"", err)
	}
}

func TestKelvinMireds(t *testing.T) {
	if got := KelvinToMireds(2700); got != 370 {
		t.Errorf("KelvinToMireds(2700) = %d, want 370", got)
	}
	if got := KelvinToMireds(6500); got != 154 {
		t.Errorf("KelvinToMireds(6500) = %d, want 154", got)
	}
	if got := MiredsToKelvin(370); got != 2703 {
		t.Errorf("MiredsToKelvin(370) = %d, want 2703", got)
	}
}

func TestColorString(t *testing.T) {
	if got := (Color{RGB: &RGB{107, 44, 145}}).String(); got != "#6b2c91" {
		t.Errorf("got %q", got)
	}
	kelvin := 2700
	if got := (Color{Kelvin: &kelvin}).String(); got != "2700K" {
		t.Errorf("got %q", got)
	}
}
