package clock

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The program prints the year of its wall clock, waits for ten minutes in each
// way that a program of a Job waits, and prints how many times ten minutes its
// monotonic clock counted.
const goProgram = `package main

import "time"

func main() {
	began := time.Now()
	time.Sleep(10 * time.Minute)
	<-time.After(10 * time.Minute)
	ticker := time.NewTicker(5 * time.Minute)
	<-ticker.C
	<-ticker.C
	println(time.Now().UTC().Year(), int(time.Since(began).Minutes())/10)
}
`

const cProgram = `#define _GNU_SOURCE
#include <linux/futex.h>
#include <poll.h>
#include <pthread.h>
#include <stdio.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

int main(void) {
	struct timespec began, now, length = {600, 0};
	clock_gettime(CLOCK_MONOTONIC, &began);
	nanosleep(&length, NULL);
	poll(NULL, 0, 600000);
	int word = 0;
	clock_gettime(CLOCK_MONOTONIC, &now);
	now.tv_sec += 600;
	syscall(SYS_futex, &word, FUTEX_WAIT_BITSET | FUTEX_PRIVATE_FLAG, 0, &now, NULL, ~0u);
	clock_gettime(CLOCK_MONOTONIC, &now);
	time_t wall = time(NULL);
	printf("%d %ld\n", gmtime(&wall)->tm_year + 1900, (now.tv_sec - began.tv_sec) / 600);
}
`

func write(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func output(t *testing.T, name string, arguments ...string) string {
	t.Helper()
	out, err := exec.Command(name, arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v: %s", name, err, out)
	}
	return strings.TrimSpace(string(out))
}

// checkClock runs a program half an hour of its clock. At this speed that is
// less than a second.
func checkClock(t *testing.T, program string, more ...string) {
	t.Helper()
	command := exec.CommandContext(t.Context(), program)
	command.Env = append([]string{WallVariable + "=1893553445000000000", SpeedVariable + "=6000"}, more...)
	began := time.Now()
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "2030 3" {
		t.Errorf("the year and the waits are %q, want %q", got, "2030 3")
	}
	if took := time.Since(began); took > 30*time.Second {
		t.Errorf("the program took %s, so it waited for the real time", took)
	}
}

func TestAGoProgramHasTheClock(t *testing.T) {
	overlay, err := Overlay(output(t, "go", "env", "GOROOT"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "program")
	output(t, "go", "build", "-overlay", overlay, "-o", program, write(t, "main.go", goProgram))
	checkClock(t, program)
}

func TestAProgramWithTheCLibraryHasTheClock(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the library is for Linux")
	}
	library, err := Library(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "program")
	output(t, "cc", "-o", program, write(t, "main.c", cProgram), "-lpthread")
	checkClock(t, program, "LD_PRELOAD="+library)
}
