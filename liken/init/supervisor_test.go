package main

// These tests cover the supervisor's helpers: exit descriptions, line
// prefixing, the death registry, and the boot reporters. A test that
// starts and stops k3s itself runs under QEMU.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime/debug"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/cluster"
)

// Each field of the runtime section adds only its own variable, and an
// unset section adds none, so k3s runs on Go's defaults.
func TestK3sRuntimeEnv(t *testing.T) {
	gib := uint64(1024 * 1024 * 1024)
	gogc := func(n int) *int { return &n }
	cases := map[string]struct {
		spec cluster.K3sRuntimeSpec
		mem  uint64
		want []string
	}{
		"absent":     {cluster.K3sRuntimeSpec{}, gib, nil},
		"percent":    {cluster.K3sRuntimeSpec{GoMemoryLimit: "25%"}, gib, []string{"GOMEMLIMIT=256MiB"}},
		"absolute":   {cluster.K3sRuntimeSpec{GoMemoryLimit: "448Mi"}, gib, []string{"GOMEMLIMIT=448MiB"}},
		"off":        {cluster.K3sRuntimeSpec{GoMemoryLimit: "off"}, gib, nil},
		"customGoGC": {cluster.K3sRuntimeSpec{GoGC: gogc(80)}, gib, []string{"GOGC=80"}},
		"both":       {cluster.K3sRuntimeSpec{GoMemoryLimit: "512Mi", GoGC: gogc(50)}, gib, []string{"GOMEMLIMIT=512MiB", "GOGC=50"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := k3sRuntimeEnv(tc.spec, tc.mem); !slices.Equal(got, tc.want) {
				t.Errorf("the environment is %v, want %v", got, tc.want)
			}
		})
	}
}

// A wait status is the kernel's packed value: the exit code is in the
// second byte and the terminating signal is in the low seven bits.
func TestDescribeExitForACleanExit(t *testing.T) {
	if got := describeExit(unix.WaitStatus(0)); got != "status 0" {
		t.Errorf("the description is %q, want %q", got, "status 0")
	}
}

func TestDescribeExitForAFailure(t *testing.T) {
	if got := describeExit(unix.WaitStatus(1 << 8)); got != "status 1" {
		t.Errorf("the description is %q, want %q", got, "status 1")
	}
}

func TestDescribeExitForASignal(t *testing.T) {
	if got := describeExit(unix.WaitStatus(unix.SIGKILL)); got != "signal killed" {
		t.Errorf("the description is %q, want %q", got, "signal killed")
	}
}

func TestLineWriterBuffersPartialLines(t *testing.T) {
	var dest bytes.Buffer
	w := &lineWriter{dest: &dest, prefix: "k3s | "}
	if n, err := w.Write([]byte("partial")); n != 7 || err != nil {
		t.Fatalf("Write returned %d, %v, want 7, nil", n, err)
	}
	if w.buf.String() != "partial" {
		t.Errorf("the buffer holds %q, want %q", w.buf.String(), "partial")
	}
	if _, err := w.Write([]byte(" line\nnext")); err != nil {
		t.Fatalf("writing the rest of the line: %v", err)
	}
	if w.buf.String() != "next" {
		t.Errorf("the buffer holds %q, want %q", w.buf.String(), "next")
	}
	if dest.String() != "k3s | partial line\n" {
		t.Errorf("the destination holds %q, want %q", dest.String(), "k3s | partial line\n")
	}
}

func newDeathRegistry() *deathRegistry {
	return &deathRegistry{
		waiters:   map[int]chan unix.WaitStatus{},
		unclaimed: map[int]unix.WaitStatus{},
		expected:  map[int]bool{},
	}
}

func TestDeathRegistryStoresAStatusUntilAwaited(t *testing.T) {
	d := newDeathRegistry()
	d.expect(42)
	d.record(42, unix.WaitStatus(0))
	if got := d.await(42); got != unix.WaitStatus(0) {
		t.Errorf("await returned %v, want %v", got, unix.WaitStatus(0))
	}
	if len(d.unclaimed) != 0 || len(d.expected) != 0 {
		t.Error("the registry still holds the claimed death, want it empty")
	}
}

func TestDeathRegistryDropsTheStatusOfAnOrphan(t *testing.T) {
	d := newDeathRegistry()
	d.record(42, unix.WaitStatus(9))
	if len(d.unclaimed) != 0 {
		t.Errorf("the registry keeps %v for a process init did not start, want nothing", d.unclaimed)
	}
}

func TestDeathRegistryStartExpectsTheChild(t *testing.T) {
	d := newDeathRegistry()
	cmd := exec.Command("true")
	if err := d.start(cmd); err != nil {
		t.Fatalf("starting the child: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	if !d.expected[cmd.Process.Pid] {
		t.Errorf("the registry does not expect the death of child %d, want it to", cmd.Process.Pid)
	}
}

func TestDeathRegistryAWokenWaiterLeavesNoExpectation(t *testing.T) {
	d := newDeathRegistry()
	d.expect(42)
	got := make(chan unix.WaitStatus, 1)
	go func() { got <- d.await(42) }()
	for {
		d.mu.Lock()
		waiting := len(d.waiters) == 1
		d.mu.Unlock()
		if waiting {
			break
		}
	}
	d.record(42, unix.WaitStatus(0))
	<-got
	if len(d.expected) != 0 || len(d.unclaimed) != 0 {
		t.Errorf("after the death was delivered, expected=%v and unclaimed=%v, want both empty", d.expected, d.unclaimed)
	}
}

func TestDeathRegistryWakesAWaiter(t *testing.T) {
	d := newDeathRegistry()
	got := make(chan unix.WaitStatus, 1)
	go func() { got <- d.await(42) }()
	// await adds its waiter under the lock, so once the loop sees the
	// waiter, record finds it.
	for {
		d.mu.Lock()
		waiting := len(d.waiters) == 1
		d.mu.Unlock()
		if waiting {
			break
		}
	}
	d.record(42, unix.WaitStatus(9))
	if status := <-got; status != unix.WaitStatus(9) {
		t.Errorf("await returned %v, want %v", status, unix.WaitStatus(9))
	}
}

func TestDescribeExitForAStoppedProcess(t *testing.T) {
	// 0x7f is the kernel's value for a stopped process. It is neither
	// an exit nor a signal, so describeExit prints it as hex.
	if got := describeExit(unix.WaitStatus(0x7f)); got != "wait status 0x7f" {
		t.Errorf("the description is %q, want %q", got, "wait status 0x7f")
	}
}

// reapForTest runs the reaper for one test, because `run` reads exit
// statuses only from the death registry. No test in this package runs
// in parallel, so the reaper collects only this test's children.
func reapForTest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		_ = reap(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

// A pidfd becomes readable when the child exits. Waiting for that
// event leaves the exit status for the reaper to collect.
func awaitZombie(t *testing.T, pid int) {
	t.Helper()
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		t.Fatalf("opening the pidfd for child %d: %v", pid, err)
	}
	defer unix.Close(fd)
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	deadline := time.Now().Add(5 * time.Second)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			t.Fatalf("child %d did not exit within 5 seconds", pid)
		}
		_, err := unix.Poll(fds, int(left.Milliseconds())+1)
		if err == unix.EINTR {
			continue
		}
		if err != nil || fds[0].Revents&unix.POLLIN == 0 {
			t.Fatalf("waiting for child %d to exit returned events %d and %v, want POLLIN", pid, fds[0].Revents, err)
		}
		return
	}
}

func TestReapCollectsAChildThatExitedBeforeTheReaperStarted(t *testing.T) {
	// The child's SIGCHLD arrives before the reaper subscribes, so only
	// the reaper's first collection can collect it.
	cmd := exec.Command("true")
	if err := deaths.start(cmd); err != nil {
		t.Fatalf("starting the child: %v", err)
	}
	awaitZombie(t, cmd.Process.Pid)
	reapForTest(t)
	got := make(chan unix.WaitStatus, 1)
	go func() { got <- deaths.await(cmd.Process.Pid) }()
	select {
	case status := <-got:
		if !status.Exited() || status.ExitStatus() != 0 {
			t.Errorf("the child ended with %v, want exit status 0", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("within 5 seconds, the reaper did not collect a child that exited before the reaper started, want it collected")
	}
}

// A zero WaitStatus reads as "status 0", so a status that the reaper
// lost or overwrote would look like a clean exit. Each child here ends
// some other way, and the console line must say how.
func TestReapReportsHowAChildEnded(t *testing.T) {
	cases := []struct {
		name   string
		script string
		want   string
	}{
		{"a nonzero exit", "exit 3", "status 3"},
		{"a signal", "kill -TERM $$", "signal terminated"},
	}
	reapForTest(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("sh", "-c", tc.script)
			if err := deaths.start(cmd); err != nil {
				t.Fatalf("starting the child: %v", err)
			}
			got := make(chan unix.WaitStatus, 1)
			go func() { got <- deaths.await(cmd.Process.Pid) }()
			select {
			case status := <-got:
				if desc := describeExit(status); desc != tc.want {
					t.Errorf("init describes the child's end as %q, want %q", desc, tc.want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the reaper did not collect the child within 5 seconds, want it collected")
			}
		})
	}
}

func openFiles(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatalf("reading /proc/self/fd: %v", err)
	}
	return len(entries)
}

// init runs until the machine stops, so a command that leaks a
// descriptor eventually exhausts them. The garbage collector is off
// because a finalizer would close an unreachable pipe and hide the
// leak. A collection that began before the test can still close the files
// of an earlier test, so the count can go down. The first pipe of a process
// makes Go's runtime open two descriptors that it keeps, so one run comes
// before the count.
func TestRunLeavesNoDescriptorOpen(t *testing.T) {
	reapForTest(t)
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	const command, output = "echo", "iptables v1.8.11 (legacy)"
	run(command, output)
	before := openFiles(t)

	for range 5 {
		run(command, output)
	}

	if after := openFiles(t); after > before {
		t.Errorf("the open descriptors went from %d to %d after five runs, want no more than before", before, after)
	}
}
