package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

func TestAReportHasALineForEachField(t *testing.T) {
	sent := []message{{Topic: "films/status", Payload: `{"files": 1}`, Retained: true}, {Topic: "films/status", Payload: `{"files": 2, "gaps": {"nfo": 3, "art": []}, "runs": [{"job": "a"}, {"job": "b"}]}`, Retained: true}}
	want := []string{"films/status#.files retained=true 2", "films/status#.gaps.art retained=true []", "films/status#.gaps.nfo retained=true 3",
		`films/status#.runs retained=true {"job":"a"}`, `films/status#.runs retained=true {"job":"b"}`}
	if got := messagesOf("report", sent, testBegan); !slices.Equal(got, want) {
		t.Errorf("messagesOf = %q, want %q", got, want)
	}
}
