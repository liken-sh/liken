package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

// reloadTimeout bounds each test of the reloader, which reads a real
// inotify descriptor and so runs outside a synctest bubble.
const reloadTimeout = 10 * time.Second

// fakeProc is a /proc with one process named mosquitto, and records the
// pids that the reloader signals.
type fakeProc struct {
	dir     string
	mu      sync.Mutex
	signals []int
	sent    chan struct{}
}

func newFakeProc(t *testing.T) *fakeProc {
	t.Helper()
	p := &fakeProc{dir: t.TempDir(), sent: make(chan struct{}, 8)}
	for pid, name := range map[int]string{42: "mosquitto\n", 7: "pause\n"} {
		dir := filepath.Join(p.dir, strconv.Itoa(pid))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "comm"), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	previous := sendHangup
	sendHangup = func(pid int) error {
		p.mu.Lock()
		p.signals = append(p.signals, pid)
		p.mu.Unlock()
		p.sent <- struct{}{}
		return nil
	}
	t.Cleanup(func() { sendHangup = previous })
	return p
}

func (p *fakeProc) signalled() []int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.signals)
}

// renew writes a certificate the way the kubelet does: a new directory,
// and a rename of the ..data link to point at it.
func renew(t *testing.T, dir, version string) {
	t.Helper()
	target := filepath.Join(dir, "..2026_"+version)
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(target), filepath.Join(dir, "..data_tmp")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "..data_tmp"), filepath.Join(dir, dataLink)); err != nil {
		t.Fatal(err)
	}
}

// startReloader runs the reloader until the test ends, and returns once
// its watch is open.
func startReloader(t *testing.T, certificates, proc string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), reloadTimeout)
	done := make(chan error, 1)
	watching := make(chan struct{})
	go func() { done <- reloadOnRenewal(ctx, certificates, proc, func(string) {}, func() { close(watching) }) }()
	select {
	case <-watching:
	case <-ctx.Done():
	}
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != context.Canceled {
			t.Errorf("the reloader returned %v, want context.Canceled", err)
		}
	})
}

func TestTheReloaderSignalsMosquittoAfterTheKubeletRenewsTheCertificate(t *testing.T) {
	proc := newFakeProc(t)
	certificates := t.TempDir()
	renew(t, certificates, "1")
	// Mosquitto started after the first certificate was written.
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(proc.dir, "42"), future, future); err != nil {
		t.Fatal(err)
	}
	startReloader(t, certificates, proc.dir)
	renew(t, certificates, "2")
	select {
	case <-proc.sent:
	case <-time.After(reloadTimeout):
	}
	// A signal at start, for a certificate older than Mosquitto, would
	// come first and make the list longer.
	if got := proc.signalled(); !slices.Equal(got, []int{42}) {
		t.Errorf("the reloader signalled %v, want mosquitto's pid 42 once, after the renewal", got)
	}
}

func TestTheReloaderSignalsAtOnceForARenewalBeforeItStarted(t *testing.T) {
	proc := newFakeProc(t)
	certificates := t.TempDir()
	// Mosquitto started before the certificate it has now was written.
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(proc.dir, "42"), past, past); err != nil {
		t.Fatal(err)
	}
	renew(t, certificates, "1")
	startReloader(t, certificates, proc.dir)
	select {
	case <-proc.sent:
	case <-time.After(reloadTimeout):
	}
	if got := proc.signalled(); !slices.Equal(got, []int{42}) {
		t.Errorf("the reloader signalled %v, want mosquitto's pid 42", got)
	}
}

func TestTheReloaderRefusesAMissingDirectory(t *testing.T) {
	err := reloadOnRenewal(context.Background(), filepath.Join(t.TempDir(), "absent"), t.TempDir(), func(string) {}, func() {})
	if err == nil {
		t.Errorf("the reloader started on a directory that does not exist")
	}
}

func TestRenewalReadsTheEventOfTheDataLink(t *testing.T) {
	cases := []struct {
		name string
		mask uint32
		file string
		want bool
	}{
		{"the rename of ..data", 0x80, "..data", true},
		{"another file", 0x100, "..2026_1", false},
		{"an overflow", 0x4000, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := renewal(inotifyEvent(c.mask, c.file)) != ""; got != c.want {
				t.Errorf("renewal of %s = %t, want %t", c.name, got, c.want)
			}
		})
	}
}

// inotifyEvent encodes one event as the kernel writes it, with its name
// padded to a multiple of 16 bytes.
func inotifyEvent(mask uint32, name string) []byte {
	padded := (len(name) + 16) / 16 * 16
	if name == "" {
		padded = 0
	}
	event := make([]byte, 16+padded)
	event[4], event[5], event[6], event[7] = byte(mask), byte(mask>>8), byte(mask>>16), byte(mask>>24)
	event[12] = byte(padded)
	copy(event[16:], name)
	return event
}
