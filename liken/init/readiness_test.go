package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

// socketCalls records the order of the shutdown and the close of the
// notify socket. The shutdown blocks on a channel that the test
// closes, so the test can delay it as a slow AfterFunc goroutine
// would.
type socketCalls struct {
	gate chan struct{}

	mu            sync.Mutex
	shutdownEnded bool
	closed        bool
	closedEarly   bool
}

func (c *socketCalls) install(t *testing.T) {
	t.Helper()
	shutdown, closeFD := shutdownNotifySocket, closeNotifySocket
	t.Cleanup(func() { shutdownNotifySocket, closeNotifySocket = shutdown, closeFD })
	shutdownNotifySocket = func(fd int) error {
		<-c.gate
		err := shutdown(fd)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.shutdownEnded = true
		return err
	}
	closeNotifySocket = func(fd int) error {
		c.mu.Lock()
		c.closed, c.closedEarly = true, !c.shutdownEnded
		c.mu.Unlock()
		return closeFD(fd)
	}
}

func (c *socketCalls) state() (closed, early bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed, c.closedEarly
}

// The kernel can give a closed descriptor's number to the next file
// that init opens, so a shutdown after the close would shut down that
// file.
func TestTheNotifySocketClosesOnlyAfterItsShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := &socketCalls{gate: make(chan struct{})}
		calls.install(t)
		path := filepath.Join(shortTempDir(t), "k3s.sock")
		fd, err := openNotifySocket(path)
		if err != nil {
			t.Fatalf("opening the notify socket: %v", err)
		}
		// The datagram waits in the socket's queue before the reader
		// starts, so the reader's first read does not block in the
		// kernel, where the bubble could not see it.
		sendReadyFrom(t, path)
		ctx, cancel := context.WithCancel(context.Background())
		// With an already canceled context, AfterFunc starts the shutdown
		// before returning. Otherwise the reader can stop the callback
		// before it starts and safely close the socket immediately.
		cancel()
		done := make(chan error, 1)
		go func() { done <- readNotifications(ctx, fd, make(chan int)) }()
		synctest.Wait()
		if closed, _ := calls.state(); closed {
			t.Error("the reader closed the socket while its shutdown had not run, want the close after the shutdown")
		}

		close(calls.gate)
		synctest.Wait()
		if closed, early := calls.state(); !closed || early {
			t.Errorf("after the shutdown, closed is %t and closed before the shutdown is %t, want a close after the shutdown", closed, early)
		}
		if err := <-done; err != nil {
			t.Errorf("the reader returned %v, want nil when its context ends", err)
		}
	})
}

// sendReadyFrom sends READY=1 to the socket with a raw sendto, which
// does not block and does not use the network poller.
func sendReadyFrom(t *testing.T, path string) {
	t.Helper()
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("creating the sending socket: %v", err)
	}
	defer unix.Close(fd)
	if err := unix.Sendto(fd, []byte("READY=1"), 0, &unix.SockaddrUnix{Name: path}); err != nil {
		t.Fatalf("sending READY=1: %v", err)
	}
}

// shortTempDir makes a temporary directory with a short path, because
// the path of a Unix socket has at most 107 bytes, and t.TempDir adds
// the test's name.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "notify")
	if err != nil {
		t.Fatalf("creating the socket's directory: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// notifySocket binds a notify socket and reads it until the test ends.
func notifySocket(t *testing.T) (string, chan int) {
	t.Helper()
	path := filepath.Join(shortTempDir(t), "k3s.sock")
	fd, err := openNotifySocket(path)
	if err != nil {
		t.Fatalf("opening the notify socket: %v", err)
	}
	ready := make(chan int, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- readNotifications(ctx, fd, ready) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("the reader of the notify socket returned %v, want nil when its context ends", err)
		}
	})
	return path, ready
}

// sdNotify sends one datagram to the socket, as sd_notify(3) does.
func sdNotify(t *testing.T, path, message string) {
	t.Helper()
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatalf("connecting to the notify socket: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(message)); err != nil {
		t.Fatalf("sending to the notify socket: %v", err)
	}
}

// This test uses a real socket in the test's own process, outside a
// synctest bubble, because it is the only test of SO_PASSCRED and of
// the parsing of the sender's credentials, which the kernel adds to
// each datagram. It connects to nothing outside the process.
func TestTheNotifySocketReportsThePidThatSentReady(t *testing.T) {
	path, ready := notifySocket(t)

	sdNotify(t, path, "STATUS=starting")
	sdNotify(t, path, "STATUS=serving\nREADY=1")

	select {
	case pid := <-ready:
		if pid != os.Getpid() {
			t.Errorf("the socket reported READY=1 from pid %d, want the sender's pid %d", pid, os.Getpid())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the socket reported no READY=1 within 10 seconds, want the sender's pid")
	}
	if len(ready) != 0 {
		t.Errorf("the socket reported %d more senders, want none for a message with no READY=1", len(ready))
	}
}
