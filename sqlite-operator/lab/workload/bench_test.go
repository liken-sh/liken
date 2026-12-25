package main

import (
	"strings"
	"testing"
	"time"
)

func TestReport(t *testing.T) {
	var out strings.Builder
	must(t, report(&out, "wait", 101, func(i int) (time.Duration, error) {
		return time.Duration(100-i) * time.Millisecond, nil
	}))
	if want := "wait\t101\t50.000\t99.000\t100.000\n"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}
