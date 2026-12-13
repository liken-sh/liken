package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// processFIFO lets a script notify the test or wait for its reply.
// Open both ends so neither open needs the other process to run first.
func processFIFO(t *testing.T, variable string) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "signal")
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	pipe, err := os.OpenFile(path, os.O_RDWR|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pipe.Close() })
	if err := pipe.SetDeadline(time.Now().Add(testTimeout)); err != nil {
		t.Fatal(err)
	}
	t.Setenv(variable, path)
	return pipe
}
