package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestTheFilesOfACopyArriveInOneSecond(t *testing.T) {
	s := &side{sandbox: &sandbox{dir: t.TempDir()}}
	folder := filepath.Join(s.claim("media"), "films")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for at := range 20 {
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprint(at)), nil, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	second := nextSecond()
	if err := s.arriveTogether(second); err != nil {
		t.Fatal(err)
	}
	for at := range 20 {
		info, err := os.Stat(filepath.Join(folder, fmt.Sprint(at)))
		if err != nil {
			t.Fatal(err)
		}
		if changed := info.Sys().(*syscall.Stat_t).Ctim.Sec; changed < second.Unix() || info.Mode() != 0o640 {
			t.Errorf("the file %d changed at %d with the mode %v, want %d or later and the mode it had", at, changed, info.Mode(), second.Unix())
		}
	}
}
