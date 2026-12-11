package main

// This file runs k3s and starts it again when it exits. Kubernetes
// orders and restarts everything above k3s, so init needs no service
// manager.
//
// As PID 1, init must collect the exit status of every process that
// exits, because the kernel reparents orphans to it. The code that
// starts a child also needs that child's status. When one goroutine
// calls wait(-1) and another calls wait(pid), whichever returns first
// takes the status and the other gets ECHILD. So only the reaper calls
// wait, and it records each status in the death registry, where the
// code that started the child reads it.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// lineWriter writes each complete line to dest with prefix in front,
// and buffers a partial line until its newline arrives. A child writes
// in chunks of any size, so without the buffer its output would break
// into init's own messages in the middle of a line. dest is usually
// `console`, which bypasses kmsg (console.go gives the reason).
type lineWriter struct {
	dest   io.Writer
	prefix string
	buf    bytes.Buffer
}

// teeOutput sends a command's stdout and stderr to its log file and to
// the console. Both get the same writer because the capped log file
// has no lock. os/exec starts a copying goroutine for each distinct
// writer, and a rotation in one goroutine would close the file while
// the other writes to it. With one writer, os/exec uses one pipe and
// one goroutine.
func teeOutput(cmd *exec.Cmd, logf, console io.Writer) {
	out := io.MultiWriter(logf, &lineWriter{dest: console, prefix: "k3s | "})
	cmd.Stdout = out
	cmd.Stderr = out
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	for {
		line, err := w.buf.ReadString('\n')
		if err != nil {
			// ReadString consumed the partial line. Put it back.
			w.buf.WriteString(line)
			break
		}
		fmt.Fprintf(w.dest, "%s%s", w.prefix, line)
	}
	return len(p), nil
}

// reap collects the exit status of every child that exits, until ctx
// is cancelled, and records each one in the death registry. It is the
// only caller of wait in init.
//
// Several SIGCHLDs can arrive as one, so each wakeup collects every
// exited child. reap subscribes to SIGCHLD before its first
// collection, so a child that exited before the subscription is
// collected by that first pass.
func reap(ctx context.Context) error {
	sigchld := make(chan os.Signal, 1)
	signal.Notify(sigchld, unix.SIGCHLD)
	defer signal.Stop(sigchld)
	for {
		collectExited(unix.Wait4, reaperFound)
		select {
		case <-ctx.Done():
			return nil
		case <-sigchld:
		}
	}
}

// collectExited collects every child that has exited, and reports to
// found when init has no child left. wait4 is unix.Wait4 outside tests.
func collectExited(wait4 func(int, *unix.WaitStatus, int, *unix.Rusage) (int, error), found *childlessReport) {
	for {
		// With WNOHANG, wait4 returns pid 0 when no child has exited.
		var status unix.WaitStatus
		pid, err := wait4(-1, &status, unix.WNOHANG, nil)
		if err == unix.ECHILD {
			// init has no child, so no process is left on the machine
			// (killeverything.go). wait4 returns the bare errno.
			found.childless()
		}
		if pid <= 0 || err != nil {
			return
		}
		deaths.record(pid, status)
	}
}

// deathRegistry passes exit statuses from the reaper to the code that
// started each process. The reaper calls `record`. `await` returns a
// status that `record` already stored, or waits for `record` to send
// it.
//
// `record` stores a status only for a pid that init started with
// `start` or marked with `expect`. The reaper also collects orphans
// such as containerd shims. Nobody awaits an orphan, so its status
// would stay in the registry, and a later child that reuses the pid
// would read it as its own.
type deathRegistry struct {
	mu        sync.Mutex
	waiters   map[int]chan unix.WaitStatus
	unclaimed map[int]unix.WaitStatus
	expected  map[int]bool
}

var deaths = &deathRegistry{
	waiters:   map[int]chan unix.WaitStatus{},
	unclaimed: map[int]unix.WaitStatus{},
	expected:  map[int]bool{},
}

// start starts cmd and marks its pid as expected. It holds the lock
// across cmd.Start because the child can exit and be collected before
// Start returns. `record` then waits for the lock, and finds the pid
// expected when it gets it.
func (d *deathRegistry) start(cmd *exec.Cmd) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := cmd.Start(); err != nil {
		return err
	}
	d.expected[cmd.Process.Pid] = true
	return nil
}

// expect marks a pid as expected, for a process that `start` did not
// start.
func (d *deathRegistry) expect(pid int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.expected[pid] = true
}

// record sends the status to a waiting `await`, stores it for an
// expected pid, or drops it for any other pid.
func (d *deathRegistry) record(pid int, status unix.WaitStatus) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if ch, ok := d.waiters[pid]; ok {
		ch <- status
		delete(d.waiters, pid)
		delete(d.expected, pid)
	} else if d.expected[pid] {
		d.unclaimed[pid] = status
	}
}

// await returns the exit status of pid, and blocks until the reaper
// collects it. pid must come from `start` or `expect`. For any other
// pid that has already exited, `record` dropped the status and await
// blocks forever.
func (d *deathRegistry) await(pid int) unix.WaitStatus {
	d.mu.Lock()
	if status, ok := d.unclaimed[pid]; ok {
		delete(d.unclaimed, pid)
		delete(d.expected, pid)
		d.mu.Unlock()
		return status
	}
	ch := make(chan unix.WaitStatus, 1)
	d.waiters[pid] = ch
	d.mu.Unlock()
	return <-ch
}

const (
	k3sBinary = "/bin/k3s"

	// The k3s log is on clusterState, in a directory apart from the
	// files that k3s writes. On a machine with a persistent disk, the
	// log survives a reboot, and the log relay mounts the directory at
	// a fixed path. containerd chooses the path of its own log, and
	// init only rotates it (logrotate.go).
	likenLogDir   = "/var/lib/rancher/k3s/liken"
	k3sLog        = likenLogDir + "/k3s.log"
	containerdLog = "/var/lib/rancher/k3s/agent/containerd/containerd.log"
)

// postMortem runs at the end of a one-shot boot. The machine has no
// shell, so it prints what a person would check by hand: the PATH that
// children inherit, and whether `iptables` resolves and runs.
func postMortem() {
	fmt.Printf("liken: post-mortem: init PATH=%s\n", os.Getenv("PATH"))
	resolved, err := filepath.EvalSymlinks("/sbin/iptables")
	if err != nil {
		fmt.Printf("liken: post-mortem: /sbin/iptables: %v\n", err)
	} else {
		fmt.Printf("liken: post-mortem: /sbin/iptables -> %s\n", resolved)
	}
	if out, ok := run("iptables", "-V"); ok {
		fmt.Printf("liken: post-mortem: iptables -V: %s\n", out)
	} else {
		fmt.Printf("liken: post-mortem: iptables -V did not succeed, output %q\n", out)
	}
}

// runNarrated runs a command, writes its output to the console as it
// arrives, with prefix on each line, and reports whether it exited with
// status 0. It is for commands whose output a person watching the boot
// should see, such as mke2fs.
func runNarrated(prefix, path string, args ...string) bool {
	cmd := exec.Command(path, args...)
	w := &lineWriter{dest: console, prefix: prefix}
	cmd.Stdout = w
	cmd.Stderr = w
	if err := deaths.start(cmd); err != nil {
		fmt.Fprintf(os.Stderr, "liken: starting %s: %v\n", path, err)
		return false
	}
	status := deaths.await(cmd.Process.Pid)
	_ = cmd.Process.Release()
	return status.Exited() && status.ExitStatus() == 0
}

// run runs a command and returns its stdout and whether it exited with
// status 0.
func run(path string, args ...string) (string, bool) {
	cmd := exec.Command(path, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", false
	}
	cmd.Stderr = nil
	if err := deaths.start(cmd); err != nil {
		return "", false
	}
	// cmd.Wait would close the pipe, but only the reaper waits, so run
	// closes it.
	buf, _ := io.ReadAll(out)
	_ = out.Close()
	status := deaths.await(cmd.Process.Pid)
	_ = cmd.Process.Release()
	return strings.TrimRight(string(buf), "\r\n"), status.Exited() && status.ExitStatus() == 0
}
