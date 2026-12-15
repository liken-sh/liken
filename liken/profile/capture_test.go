//go:build likenprofile

package profile

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCaptureDuration(t *testing.T) {
	for _, c := range []struct {
		input string
		want  time.Duration
	}{
		{"0", 0},
		{"1", time.Second},
		{"600", 10 * time.Minute},
		{"601", 0},
		{"-10", 0},
		{"9999999999999999999999999", 0},
		{"", 0},
	} {
		t.Run(c.input, func(t *testing.T) {
			if got := duration(c.input); got != c.want {
				t.Errorf("duration(%q) = %s, want %s", c.input, got, c.want)
			}
		})
	}
}

func TestCaptureRequiresANewPrivateDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "liken-profile")
	request, err := openPipes(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer request.Close()

	checkMode(t, dir, os.ModeDir|0700)
	checkMode(t, filepath.Join(dir, "request"), os.ModeNamedPipe|0600)
	checkMode(t, filepath.Join(dir, "done"), os.ModeNamedPipe|0600)
	if _, err := openPipes(dir); !os.IsExist(err) {
		t.Errorf("opening pipes in an existing directory returned %v", err)
	}
}

func checkMode(t *testing.T, name string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != want {
		t.Errorf("%s mode = %s, want %s", name, info.Mode(), want)
	}
}

// No CPU samples are needed to check that the three profiles close
// before the probe receives its acknowledgement.
func TestACaptureWritesThreeCompleteProfiles(t *testing.T) {
	dir := t.TempDir()
	if err := capture(dir, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	checkProfile(t, dir, "cpu.pprof")
	checkProfile(t, dir, "allocs-before.pprof")
	checkProfile(t, dir, "allocs-after.pprof")
}

func checkProfile(t *testing.T, dir, name string) {
	t.Helper()
	file, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if n, err := io.Copy(io.Discard, reader); err != nil || n == 0 {
		t.Errorf("reading %s returned %d bytes and error %v, want a complete profile", name, n, err)
	}
}
