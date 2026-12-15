//go:build likenprofile

// Package profile enables CPU and allocation profiles in lab builds.
package profile

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// Label identifies the work of the current goroutine and its children.
// An empty domain clears the label between passes.
func Label(domain string) {
	ctx := context.Background()
	if domain != "" {
		ctx = pprof.WithLabels(ctx, pprof.Labels("domain", domain))
	}
	pprof.SetGoroutineLabels(ctx)
}

// Start accepts one capture at a time. The lab probe writes seconds
// to request, immediately opens done for reading and waits for "ok".
// A missing probe must never hold up the machine or the next capture.
func Start(dir string) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "profiling stopped after a panic: %v\n", r)
			}
		}()
		if err := serve(dir); err != nil {
			fmt.Fprintf(os.Stderr, "profiling stopped: %v\n", err)
		}
	}()
}

func serve(dir string) error {
	request, err := openPipes(dir)
	if err != nil {
		return err
	}
	defer request.Close()
	scanner := bufio.NewScanner(request)
	for scanner.Scan() {
		outcome := "ok"
		if err := capture(dir, duration(scanner.Text())); err != nil {
			fmt.Fprintf(os.Stderr, "capturing profiles: %v\n", err)
			outcome = "failed"
		}
		// The probe can disappear while a capture runs. Without a
		// reader a blocking open would wait for it forever.
		done, err := os.OpenFile(filepath.Join(dir, "done"), os.O_WRONLY|unix.O_NONBLOCK, 0)
		if err == nil {
			fmt.Fprintln(done, outcome)
			done.Close()
		}
	}
	return scanner.Err()
}

func openPipes(dir string) (*os.File, error) {
	// The operator images may lack /run. Never reuse an existing
	// profile directory, where another process could plant links.
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	for _, name := range []string{"request", "done"} {
		if err := unix.Mkfifo(filepath.Join(dir, name), 0600); err != nil {
			return nil, err
		}
	}
	// Holding a writer prevents EOF when the probe closes its end.
	return os.OpenFile(filepath.Join(dir, "request"), os.O_RDWR|unix.O_NONBLOCK, 0)
}

func duration(s string) time.Duration {
	seconds, err := strconv.Atoi(s)
	if err != nil || seconds < 1 || seconds > 600 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func capture(dir string, d time.Duration) error {
	if d == 0 {
		return fmt.Errorf("write a duration of 1 to 600 seconds to request")
	}
	if err := allocs(filepath.Join(dir, "allocs-before.pprof")); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(dir, "cpu.pprof"))
	if err != nil {
		return err
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		f.Close()
		return err
	}
	time.Sleep(d)
	pprof.StopCPUProfile()
	if err := f.Close(); err != nil {
		return err
	}
	return allocs(filepath.Join(dir, "allocs-after.pprof"))
}

func allocs(path string) error {
	// The allocation profile can lag until the next collection.
	// Do both collections outside the CPU sample.
	runtime.GC()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := pprof.Lookup("allocs").WriteTo(f, 0); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
