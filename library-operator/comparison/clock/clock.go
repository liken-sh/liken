// Package clock builds a program so that its clock is the one that the
// comparison gives it: a wall clock that stands still, and a monotonic clock
// that can run faster than the real one.
//
// Two programs that run at different moments then write the same times. A
// pace between two requests, or a wait before a next pass, also takes a
// fraction of its time.
//
// A Go program reads the kernel's clock with no call that something outside it
// can answer, so the change is in the packages time and runtime of
// the toolchain, through the -overlay flag of go build. The source of the program
// does not change. Every other program gets clock.so, which LD_PRELOAD puts
// in front of the C library (preload/clock.c).
package clock

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The two variables that the clock of a program reads: the wall clock in
// nanoseconds since 1970, and how many times faster than the real one the
// monotonic clock runs. A program without them has the real clock.
const (
	WallVariable  = "COMPARISON_CLOCK"
	SpeedVariable = "COMPARISON_SPEED"
)

// What the package time gets. The names are its own, and every read of the
// clock in the package goes through them.
const timeAddition = `package time

import (
	"syscall"
	_ "unsafe" // for go:linkname
)

var comparisonWall, comparisonSpeed = comparisonVariables()

//go:linkname comparisonSleepSpeed runtime.comparisonSpeed
var comparisonSleepSpeed int64

func init() { comparisonSleepSpeed = comparisonSpeed }

func comparisonVariables() (wall, speed int64) {
	return comparisonNumber("` + WallVariable + `", 0), max(1, comparisonNumber("` + SpeedVariable + `", 1))
}

func comparisonNumber(name string, otherwise int64) int64 {
	text, _ := syscall.Getenv(name)
	if text == "" {
		return otherwise
	}
	number := int64(0)
	for _, digit := range []byte(text) {
		if digit < '0' || digit > '9' {
			return otherwise
		}
		number = number*10 + int64(digit-'0')
	}
	return number
}

func comparisonNano() int64 { return runtimeNano() * comparisonSpeed }

func comparisonNow() (sec int64, nsec int32, mono int64) {
	sec, nsec, mono = runtimeNow()
	if comparisonWall != 0 {
		sec, nsec = comparisonWall/1e9, int32(comparisonWall%1e9)
	}
	return sec, nsec, mono * comparisonSpeed
}

// ComparisonReal is how much of the real time a duration of this clock takes.
func comparisonReal(d Duration) Duration {
	if d <= 0 || comparisonSpeed == 1 {
		return d
	}
	return max(1, d/Duration(comparisonSpeed))
}
`

// Sleep is in the package runtime, which reads no variable of the process so
// early. The package time gives it the speed.
const runtimeAddition = `package runtime

import _ "unsafe" // for go:linkname

//go:linkname comparisonSpeed
var comparisonSpeed int64

func comparisonReal(ns int64) int64 {
	if ns <= 0 || comparisonSpeed <= 1 {
		return ns
	}
	return max(1, ns/comparisonSpeed)
}
`

// One change of a file of the toolchain. Each must match as often as it says,
// so a toolchain with another source fails the build and never gives a program
// whose clock is half changed.
type change struct {
	old, new string
	count    int
}

var changes = map[string][]change{
	"runtime/time.go": {
		{"func timeSleep(ns int64) {\n", "func timeSleep(ns int64) {\n\tns = comparisonReal(ns)\n", 1},
	},
	"time/time.go": {
		{"runtimeNano()-startNano", "comparisonNano()-startNano", 2},
		{"sec, nsec, mono := runtimeNow()", "sec, nsec, mono := comparisonNow()", 1},
		{"var startNano int64 = runtimeNano() - 1", "var startNano int64 = comparisonNano() - 1", 1},
	},
	"time/sleep.go": {
		{"t := runtimeNano() + int64(d)", "t := runtimeNano() + int64(comparisonReal(d))", 1},
	},
	"time/tick.go": {
		{"newTimer(when(d), int64(d),", "newTimer(when(d), int64(comparisonReal(d)),", 1},
		{"resetTimer((*Timer)(unsafe.Pointer(t)), when(d), int64(d))", "resetTimer((*Timer)(unsafe.Pointer(t)), when(d), int64(comparisonReal(d)))", 1},
	},
}

// Overlay writes the changed files of the toolchain at goroot under dir, and
// returns the path of the file that go build takes as -overlay.
func Overlay(goroot, dir string) (string, error) {
	replace := map[string]string{}
	put := func(name, text string) error {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		replace[filepath.Join(goroot, "src", filepath.FromSlash(name))] = path
		return os.WriteFile(path, []byte(text), 0o644)
	}
	for name, edits := range changes {
		data, err := os.ReadFile(filepath.Join(goroot, "src", filepath.FromSlash(name)))
		if err != nil {
			return "", err
		}
		text := string(data)
		for _, edit := range edits {
			if got := strings.Count(text, edit.old); got != edit.count {
				return "", fmt.Errorf("%s of this toolchain has %q %d times, want %d: change clock.go for it",
					name, edit.old, got, edit.count)
			}
			text = strings.ReplaceAll(text, edit.old, edit.new)
		}
		if err := put(name, text); err != nil {
			return "", err
		}
	}
	if err := errors.Join(put("time/comparison.go", timeAddition), put("runtime/comparison.go", runtimeAddition)); err != nil {
		return "", err
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "overlay.json")
	return path, os.WriteFile(path, data, 0o644)
}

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
