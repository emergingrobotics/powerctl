package main

import (
	"reflect"
	"testing"
)

func TestSuggest(t *testing.T) {
	candidates := []string{"warm", "red", "dim"}
	requireDeepEqual(t, suggest("wram", candidates), []string{"warm"})
	requireDeepEqual(t, suggest("zzzz", candidates), []string{})
	requireDeepEqual(t, suggest("WARM", candidates), []string{"warm"})
	requireDeepEqual(t, suggest("re", []string{"red", "rec", "reb", "rex", "zzzz"}), []string{"reb", "rec", "red"})
	requireDeepEqual(t, suggest("lab", []string{"lab-x", "lab", "lad"}), []string{"lab", "lad", "lab-x"})
}

func requireDeepEqual(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}
