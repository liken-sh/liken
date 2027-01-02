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

func TestTheNameOfATemporaryFileIsNoDifferenceInACall(t *testing.T) {
	for name, pair := range map[string][2]string{
		"a random number":  {`["-y","/a/.pull.liken-tmp-job-7-trailer-files","/a/.remux.liken-tmp-job-7-trailer-files.mp4"]`, `["-y","/a/.pull.liken-tmp-job-7-trailer-files-488883516","/a/.remux.liken-tmp-job-7-trailer-files-488883516.mp4"]`},
		"another Job's":    {`["a.liken-tmp-one.srt"]`, `["a.liken-tmp-two-3.srt"]`},
		"no name of these": {`["-12","/a/b-12.mp4"]`, `["-12","/a/b-12.mp4"]`},
	} {
		t.Run(name, func(t *testing.T) {
			if one, other := callText([]byte(pair[0])), callText([]byte(pair[1])); one != other {
				t.Errorf("%s is not %s", one, other)
			}
		})
	}
	if one, other := callText([]byte(`["/a/.pull.liken-tmp-job"]`)), callText([]byte(`["/b/.pull.liken-tmp-job"]`)); one == other {
		t.Errorf("both are %s", one)
	}
}
