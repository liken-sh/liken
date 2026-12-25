package peers

import (
	"reflect"
	"testing"
	"time"
)

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal(t testing.TB, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func receive[T any](t testing.TB, c <-chan T) T {
	t.Helper()
	// Bound each expected event, including shutdown.
	select {
	case v := <-c:
		return v
	case <-time.After(70 * time.Second):
		t.Fatal("event did not arrive")
		panic("unreachable")
	}
}
