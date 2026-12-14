package main

// The control client opens an inotify watch of the socket's name,
// checks once for the socket, and checks again on each event. These
// tests send the events from a fake watch, because a real inotify
// descriptor would stop the clock of a synctest bubble.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// socketWatch is a fake inotify watch of one name. The channel is made
// by the code that opens the watch, so it belongs to the same bubble.
type socketWatch struct {
	mu     sync.Mutex
	events chan struct{}
}

func (w *socketWatch) open(context.Context, string, string) (<-chan struct{}, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = make(chan struct{}, 1)
	return w.events, nil
}

// wake sends one inotify event to the open watch, or nothing when no
// watch is open.
func (w *socketWatch) wake() {
	w.mu.Lock()
	defer w.mu.Unlock()
	select {
	case w.events <- struct{}{}:
	default:
	}
}

func TestWaitForWPASocketLooksAgainOnAnInotifyEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		socket := filepath.Join(t.TempDir(), "wlan0")
		watch := &socketWatch{}
		created := make(chan error, 1)
		go func() {
			time.Sleep(20 * time.Millisecond)
			err := os.WriteFile(socket, nil, 0o600)
			watch.wake()
			created <- err
		}()

		begin := time.Now()
		err := waitForWPASocket(t.Context(), socket, wpaSocketTimeout, watch.open)
		if err := <-created; err != nil {
			t.Fatalf("creating the socket: %v", err)
		}
		if err != nil {
			t.Errorf("waitForWPASocket returned %v, want nil once the socket exists", err)
		}
		if elapsed := time.Since(begin); elapsed != 20*time.Millisecond {
			t.Errorf("the wait took %s, want 20ms, when the inotify event arrived", elapsed)
		}
	})
}

func TestWaitForWPASocketReturnsAnErrorAtItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// A supplicant that failed to start must not block the boot.
		absent := filepath.Join(t.TempDir(), "wlan0")
		start := time.Now()
		err := waitForWPASocket(t.Context(), absent, wpaSocketTimeout, (&socketWatch{}).open)
		if err == nil {
			t.Fatal("waitForWPASocket returned no error, want one for a socket that never appears")
		}
		if elapsed := time.Since(start); elapsed != wpaSocketTimeout {
			t.Errorf("the wait gave up after %s, want its deadline, %s", elapsed, wpaSocketTimeout)
		}
		if !strings.Contains(err.Error(), absent) {
			t.Errorf("the error is %v, want it to name %s", err, absent)
		}
	})
}
