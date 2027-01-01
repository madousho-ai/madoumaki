package testutil

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Eq fails the test unless got deeply equals want, printing both also as JSON, where nested
// pointers and nil versus empty slices show.
func Eq[T any](t testing.TB, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Fatalf("%s:\n got %+v\nwant %+v\n got %s\nwant %s", what, got, want, g, w)
	}
}
