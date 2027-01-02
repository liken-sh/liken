package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestARunThatGoesOnStaysOnTheDisk(t *testing.T) {
	s := &settings{work: t.TempDir()}
	dir := func(age int) string { return filepath.Join(s.work, "runs", fmt.Sprint(age)) }
	for age := range 5 {
		when := time.Now().Add(-time.Duration(age) * time.Hour)
		if err := os.MkdirAll(dir(age), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir(age), when, when); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.use(dir(4)); err != nil {
		t.Fatal(err)
	}
	if err := s.removeOldRuns(); err != nil {
		t.Fatal(err)
	}
	for age, want := range map[int]bool{0: true, 1: true, 2: false, 3: false, 4: true} {
		if _, err := os.Stat(dir(age)); (err == nil) != want {
			t.Errorf("the run that is %d hours old is there: %v, want %v", age, err == nil, want)
		}
	}
}
