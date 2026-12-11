package main

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// killEverything sends SIGTERM to every process except init, and then
// SIGKILL to every process that is left. The containers keep running
// after k3s stops, and the SIGTERM lets them stop cleanly.
func killEverything() {
	stopEveryProcess(func(sig unix.Signal) error { return unix.Kill(-1, sig) }, reaperFound.noChild())
}

// killGrace is how long killEverything waits after SIGTERM before it
// sends SIGKILL to the processes that are still running.
const killGrace = 5 * time.Second

// stopEveryProcess does the work of killEverything. Its arguments let
// a test replace the signals and the reaper: signalAll sends a signal
// to every process except init, and noneLeft closes when the reaper
// finds that init has no child.
//
// Every process on the machine descends from init. A process whose
// parent exits is adopted by init, or by a subreaper below init, such
// as a containerd shim, so it stays a descendant of init. So when init
// has no child, no other process is left, and the SIGKILL goes out at
// once. Otherwise it goes out after killGrace, for a process that
// ignores SIGTERM or takes longer to stop.
//
// kill(-1) returns ESRCH when it finds no process to signal, so a
// machine that has none left skips the wait too. That also covers the
// case where every child exited before the reaper's last pass.
func stopEveryProcess(signalAll func(unix.Signal) error, noneLeft <-chan struct{}) {
	fmt.Println("liken: stopping every remaining process")
	if err := signalAll(unix.SIGTERM); !errors.Is(err, unix.ESRCH) {
		select {
		case <-noneLeft:
		case <-time.After(killGrace):
		}
	}
	_ = signalAll(unix.SIGKILL)
}

// childlessReport passes the reaper's finding that init has no child to
// the code that waits for it.
type childlessReport struct {
	mu      sync.Mutex
	waiters []chan struct{}
}

// reaperFound is the report of this boot's reaper.
var reaperFound = &childlessReport{}

// noChild returns a channel that closes at the reaper's next pass that
// finds no child. A caller asks before it signals the processes, so a
// pass that follows the last exit closes the channel.
func (r *childlessReport) noChild() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	ch := make(chan struct{})
	r.waiters = append(r.waiters, ch)
	return ch
}

// childless closes every channel that noChild returned. The reaper
// calls it when wait4 returns ECHILD.
func (r *childlessReport) childless() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ch := range r.waiters {
		close(ch)
	}
	r.waiters = nil
}
