package main

import (
	"reflect"
	"testing"
	"time"
)

func TestParseArgs(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		wantWords []string
		check     func(t *testing.T, options GlobalOptions)
		wantErr   bool
	}{
		{name: "force before target", args: []string{"--force", "dgx2", "off"}, wantWords: []string{"dgx2", "off"},
			check: func(t *testing.T, o GlobalOptions) { requireTrue(t, o.Force, "Force") }},
		{name: "flag after words", args: []string{"dgx2", "off", "-f"}, wantWords: []string{"dgx2", "off"},
			check: func(t *testing.T, o GlobalOptions) { requireTrue(t, o.Force, "Force") }},
		{name: "short output", args: []string{"-o", "json", "status"}, wantWords: []string{"status"},
			check: func(t *testing.T, o GlobalOptions) { requireEqual(t, o.Output, "json") }},
		{name: "long output equals", args: []string{"--output=json", "status"}, wantWords: []string{"status"},
			check: func(t *testing.T, o GlobalOptions) { requireEqual(t, o.Output, "json") }},
		{name: "negative level", args: []string{"desk-lamp", "-10"}, wantWords: []string{"desk-lamp", "-10"}},
		{name: "relative percent", args: []string{"desk-lamp", "+10%"}, wantWords: []string{"desk-lamp", "+10%"}},
		{name: "double dash", args: []string{"--", "-weird"}, wantWords: []string{"-weird"}},
		{name: "double dash keeps flags positional", args: []string{"--", "-f"}, wantWords: []string{"-f"},
			check: func(t *testing.T, o GlobalOptions) { requireTrue(t, !o.Force, "Force must stay false") }},
		{name: "unknown flag", args: []string{"--bogus"}, wantErr: true},
		{name: "bad timeout", args: []string{"-t", "x"}, wantErr: true},
		{name: "non-positive timeout", args: []string{"-t", "0s"}, wantErr: true},
		{name: "missing value", args: []string{"-o"}, wantErr: true},
		{name: "good timeout", args: []string{"-t", "2s"}, wantWords: []string{},
			check: func(t *testing.T, o GlobalOptions) { requireEqual(t, o.Timeout, 2*time.Second) }},
		{name: "config and groups", args: []string{"--config", "a.yaml", "--groups=b.yaml", "list"}, wantWords: []string{"list"},
			check: func(t *testing.T, o GlobalOptions) {
				requireEqual(t, o.ConfigPath, "a.yaml")
				requireEqual(t, o.GroupsPath, "b.yaml")
			}},
		{name: "booleans", args: []string{"-n", "-v", "-q"}, wantWords: []string{},
			check: func(t *testing.T, o GlobalOptions) {
				requireTrue(t, o.DryRun && o.Verbose && o.Quiet, "dry-run, verbose and quiet")
			}},
		{name: "defaults", args: []string{"list"}, wantWords: []string{"list"},
			check: func(t *testing.T, o GlobalOptions) { requireEqual(t, o.Output, "text") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			options, words, err := parseArgs(c.args)
			if c.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(words, c.wantWords) {
				t.Fatalf("words = %v, want %v", words, c.wantWords)
			}
			if c.check != nil {
				c.check(t, options)
			}
		})
	}
}

func requireTrue(t *testing.T, condition bool, what string) {
	t.Helper()
	if !condition {
		t.Fatalf("expected %s", what)
	}
}

func requireEqual[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}
