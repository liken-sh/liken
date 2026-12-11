package main

// The reboot path sends SIGTERM to every process, and SIGKILL to what
// is left. Every process on the machine descends from init, so when the
// reaper finds no child of init, no process is left, and the reboot
// need not wait out the rest of its 5 seconds.

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

// signalledAll records each signal that stopEveryProcess sends to every
// process, with the time it sent it.
type signalledAll struct {
	mu    sync.Mutex
	sent  []unix.Signal
	times []time.Duration
	begin time.Time
}

func (s *signalledAll) send(sig unix.Signal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, sig)
	s.times = append(s.times, time.Since(s.begin))
	return nil
}

func TestKillEverythingSendsSIGKILLAsSoonAsNoProcessIsLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		all := &signalledAll{begin: time.Now()}
		noneLeft := make(chan struct{})
		go func() {
			time.Sleep(1200 * time.Millisecond)
			close(noneLeft)
		}()

		stopEveryProcess(all.send, noneLeft)

		if !slices.Equal(all.sent, []unix.Signal{unix.SIGTERM, unix.SIGKILL}) {
			t.Fatalf("signals %v, want SIGTERM then SIGKILL", all.sent)
		}
		if all.times[1] != 1200*time.Millisecond {
			t.Errorf("SIGKILL went out after %s, want 1.2s, when the reaper found no process left", all.times[1])
		}
	})
}

func TestKillEverythingSendsSIGKILLAfterFiveSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		all := &signalledAll{begin: time.Now()}

		stopEveryProcess(all.send, make(chan struct{}))

		if !slices.Equal(all.sent, []unix.Signal{unix.SIGTERM, unix.SIGKILL}) {
			t.Fatalf("signals %v, want SIGTERM then SIGKILL", all.sent)
		}
		if all.times[1] != 5*time.Second {
			t.Errorf("SIGKILL went out after %s, want 5s while a process is left", all.times[1])
		}
	})
}

// wait4Answers is a wait4 that returns each answer in turn, as the
// kernel would to one pass of the reaper.
type wait4Answers []struct {
	pid int
	err error
}

func (a *wait4Answers) wait4(int, *unix.WaitStatus, int, *unix.Rusage) (int, error) {
	next := (*a)[0]
	*a = (*a)[1:]
	return next.pid, next.err
}

func TestTheReaperReportsWhenNoChildIsLeft(t *testing.T) {
	cases := []struct {
		name     string
		answers  wait4Answers
		reported bool
	}{
		{"the last child was collected", wait4Answers{{pid: 42}, {err: unix.ECHILD}}, true},
		{"a child still runs", wait4Answers{{pid: 42}, {pid: 0}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found := &childlessReport{}
			noneLeft := found.noChild()

			collectExited(c.answers.wait4, found)

			select {
			case <-noneLeft:
				if !c.reported {
					t.Error("the reaper reported that no child is left, want no report while a child runs")
				}
			default:
				if c.reported {
					t.Error("the reaper did not report that no child is left after wait4 returned ECHILD, want the report")
				}
			}
		})
	}
}
