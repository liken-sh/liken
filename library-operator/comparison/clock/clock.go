// Package clock builds a program so that its clock is the one that the
// comparison gives it: a wall clock that stands still, and a monotonic clock
// that can run faster than the real one.
//
// Two programs that run at different moments then write the same times. A
// pace between two requests, or a wait before a next pass, also takes a
// fraction of its time.
//
// A program gets clock.so, which LD_PRELOAD puts in front of the C library
// (preload/clock.c).
package clock

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// The two variables that the clock of a program reads: the wall clock in
// nanoseconds since 1970, and how many times faster than the real one the
// monotonic clock runs. A program without them has the real clock.
const (
	WallVariable  = "COMPARISON_CLOCK"
	SpeedVariable = "COMPARISON_SPEED"
)

//go:embed preload/clock.c
var source []byte

// Library compiles the library for LD_PRELOAD under dir.
func Library(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	from, to := filepath.Join(dir, "clock.c"), filepath.Join(dir, "clock.so")
	if err := os.WriteFile(from, source, 0o644); err != nil {
		return "", err
	}
	out, err := exec.Command("cc", "-O2", "-Wall", "-Werror", "-shared", "-fPIC", "-o", to, from, "-ldl").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("compiling clock.c: %w: %s", err, out)
	}
	return to, nil
}
