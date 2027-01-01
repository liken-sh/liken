package main

// Each daemon in these tests is a real child process.

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// daemons returns a start function for superviseDaemon, and a channel
// that receives each process it starts.
func daemons(t *testing.T, name string, args ...string) (func() (*exec.Cmd, error), chan *exec.Cmd) {
	t.Helper()
	started := make(chan *exec.Cmd, 4)
	return func() (*exec.Cmd, error) {
		ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
		t.Cleanup(cancel)
		daemon := exec.CommandContext(ctx, name, args...)
		// A daemon with no work waits on stdin until the supervisor signals it.
		input, err := daemon.StdinPipe()
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { _ = input.Close() })
		err = daemon.Start()
		if err == nil {
			t.Cleanup(func() { _ = daemon.Process.Kill() })
			started <- daemon
		}
		return daemon, err
	}, started
}

func awaitDaemon[T any](t *testing.T, started <-chan T) T {
	t.Helper()
	select {
	case value := <-started:
		return value
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for the supervisor")
	}
	var zero T
	return zero
}

func supervising(run func() int) chan int {
	status := make(chan int, 1)
	go func() { status <- run() }()
	return status
}

func TestANewDeclarationRestartsPipeWireInPlace(t *testing.T) {
	start, started := daemons(t, "cat")
	changes := make(chan struct{}, 1)
	stale := true
	status := supervising(func() int {
		return superviseDaemon("PipeWire", "", start, changes, func() bool { return stale }, nil, nil)
	})
	awaitDaemon(t, started)

	changes <- struct{}{}
	second := awaitDaemon(t, started)
	stale = false

	// A signal that the supervisor didn't send ends the new PipeWire, and so
	// the container. SIGSEGV and SIGABRT also dump core, and the machine's
	// handler of core dumps can hold the process for longer than testTimeout.
	_ = second.Process.Signal(syscall.SIGUSR1)
	if got, want := awaitDaemon(t, status), 128+int(syscall.SIGUSR1); got != want {
		t.Errorf("the container exited with %d, want %d", got, want)
	}
	if len(started) != 0 {
		t.Error("the first process started PipeWire again after a crash, want no start")
	}
}

// One write of the drop-in can deliver two changes, and the second one
// finds a PipeWire that already loaded it.
func TestAChangeToTheDeclarationPipeWireRunsRestartsNothing(t *testing.T) {
	start, started := daemons(t, "cat")
	changes := make(chan struct{}, 1)
	stop := make(chan os.Signal, 1)
	status := supervising(func() int {
		return superviseDaemon("PipeWire", "", start, changes, func() bool { return false }, nil, stop)
	})
	awaitDaemon(t, started)

	changes <- struct{}{}
	stop <- syscall.SIGTERM

	if got, want := awaitDaemon(t, status), 128+int(syscall.SIGTERM); got != want {
		t.Errorf("the container exited with %d, want %d", got, want)
	}
	if len(started) != 0 {
		t.Error("the first process started PipeWire again for a declaration it runs, want no start")
	}
}

func TestWirePlumberStartsAgainOnlyAfterANewPipeWire(t *testing.T) {
	cases := []struct {
		name     string
		replaced bool
		starts   int
	}{
		{"a new PipeWire replaced the one it served", true, 2},
		{"the PipeWire it served still runs", false, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start, started := daemons(t, "sh", "-c", "exit 3")
			replacements := 0
			replaced := func(pipewireIdentity) bool {
				replacements++
				return c.replaced && replacements == 1
			}

			status := superviseDaemon("WirePlumber", "", start, nil, nil, &wireplumberWatch{replaced: replaced}, nil)

			if status != 3 {
				t.Errorf("the container exited with %d, want WirePlumber's 3", status)
			}
			if len(started) != c.starts {
				t.Errorf("the first process started WirePlumber %d times, want %d", len(started), c.starts)
			}
		})
	}
}

func TestAStartThatFailsEndsTheContainer(t *testing.T) {
	start := func() (*exec.Cmd, error) {
		daemon := exec.Command(filepath.Join(t.TempDir(), "absent"))
		return daemon, daemon.Start()
	}

	if status := superviseDaemon("PipeWire", "", start, nil, nil, nil, nil); status != 1 {
		t.Errorf("the container exited with %d, want 1", status)
	}
}

// A new bind at the same path is a new identity, and a missing socket
// is the zero identity.
func TestAPipeWireIsTheSocketItBound(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "pipewire-0")
	if got := currentPipewire(socket); got != (pipewireIdentity{}) {
		t.Fatalf("a missing socket reads as %+v, want the zero identity", got)
	}
	if awaitPipewire(socket, 0) {
		t.Fatal("awaitPipewire on a missing socket = true, want false")
	}

	first, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listening on the socket: %v", err)
	}
	before := currentPipewire(socket)
	if before == (pipewireIdentity{}) || !awaitPipewire(socket, 0) {
		t.Fatal("a listening socket reads as no PipeWire, want a PipeWire")
	}
	_ = first.Close()

	second, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listening on the socket again: %v", err)
	}
	defer func() { _ = second.Close() }()
	if after := currentPipewire(socket); after == before {
		t.Errorf("a new bind reads as %+v, the same PipeWire as before, want a new identity", after)
	}
}

func TestRegistrationLossEndsOnlyWirePlumber(t *testing.T) {
	start, started := daemons(t, "cat")
	watch := &wireplumberWatch{
		terminationLog: filepath.Join(t.TempDir(), "termination-log"),
		lost:           func(context.Context) bool { return true },
		replaced: func(pipewireIdentity) bool {
			t.Error("checked for a replacement PipeWire after losing registration")
			return false
		},
	}
	status := superviseDaemon("WirePlumber", "", start, nil, nil, watch, nil)
	child := awaitDaemon(t, started)
	if status != 1 || child.ProcessState == nil {
		t.Fatalf("container status %d, child %v, want 1 and a reaped child", status, child.ProcessState)
	}
	message, err := os.ReadFile(watch.terminationLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(message), "WirePlumber") || !strings.Contains(string(message), "registration") {
		t.Errorf("termination message %q does not explain the lost WirePlumber registration", message)
	}
}

func TestRegistrationWatchEndsBeforeReplacingWirePlumber(t *testing.T) {
	start, started := daemons(t, "sh", "-c", "exit 3")
	closed := make(chan struct{}, 2)
	watch := &wireplumberWatch{
		lost: func(ctx context.Context) bool {
			<-ctx.Done()
			closed <- struct{}{}
			return false
		},
		replaced: func(pipewireIdentity) bool {
			if len(closed) != len(started) {
				t.Error("checked for a replacement while still watching the old process")
			}
			return len(started) == 1
		},
	}
	if got := superviseDaemon("WirePlumber", "", start, nil, nil, watch, nil); got != 3 || len(closed) != 2 {
		t.Errorf("exit status %d after %d watches, want status 3 after 2 watches", got, len(closed))
	}
}
