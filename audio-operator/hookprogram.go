package main

// The copy of this binary on the machine, and the CDI hook that runs it.
//
// The container runtime runs a hook outside every container, so the
// program must be a file on the machine. The operator copies its own
// static binary into its plugin directory, which its pod mounts at the
// same path. The file stays when the pod ends, because a spec on disk
// can name it while no operator runs, and a kubelet that restarts a
// container does not ask the driver again.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// runningProgram is the binary of this process.
const runningProgram = "/proc/self/exe"

// realtimeHookTimeout is in seconds. The runtime kills a hook that takes
// longer, and then refuses to start the container. The hook itself takes
// a few milliseconds, but it competes for the CPU on the busy machines
// that it is for. So the timeout is long enough for a slow start, and
// only ends a hook that would never return.
const realtimeHookTimeout = 10

func hookProgramPath() string {
	return filepath.Join(draPluginDir, "audio-operator")
}

// hookProgram is a copy of the binary that has run on this machine.
// installHookProgram is the only place that sets the path, after a run
// that worked. The zero value stands for no such copy, and gives no
// hooks.
type hookProgram struct{ path string }

// realtimeHooks returns the hook for a device whose DeviceClass allows
// realtime priority, or none when the program can't run. The runtime
// refuses to start a container when it cannot run a hook, and a
// container at normal priority is better than none. The file can also
// disappear after the install, so each call looks for it again.
//
// A container with two such devices gets the hook twice, because the
// runtime appends the edits of each device. That is harmless, because
// the second run sets the same limit again. The hook can't move to the
// edits of the whole spec, which the runtime applies once, because those
// also reach a container that uses only the claim's other devices.
func (p hookProgram) realtimeHooks(consumer string) []cdiHook {
	if p.path == "" || !executable(p.path) {
		fmt.Fprintf(os.Stderr, "dra: %s gets no realtime priority, because this machine has no working copy of the program at %s\n",
			consumer, hookProgramPath())
		return nil
	}
	return []cdiHook{{
		HookName: "createRuntime",
		Path:     p.path,
		Args:     []string{"audio-operator", allowRealtimeMode},
		Timeout:  realtimeHookTimeout,
	}}
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// installHookProgram copies the program to the machine and runs the copy
// once. A copy that doesn't run is written again and gets a second try.
// When no new copy can be written, the copy of an earlier operator does
// the same work, if it runs.
//
// The run can't find a file system that the machine mounts with noexec.
// containerd asks for a writable mount of the plugin directory, and runc
// then clears noexec from the mount in the pod, so the copy runs here and
// not on the machine.
func installHookProgram(ctx context.Context, program string) hookProgram {
	path := hookProgramPath()
	var copied error
	if !executable(path) || !sameContent(program, path) {
		copied = replaceProgram(program, path)
	}
	ran := runOnce(ctx, path)
	if ran != nil {
		if copied = replaceProgram(program, path); copied == nil {
			ran = runOnce(ctx, path)
		}
	}
	if ran != nil {
		fmt.Fprintf(os.Stderr, "dra: no container gets realtime priority, because the program for it doesn't run: %v\n",
			errors.Join(copied, ran))
		return hookProgram{}
	}
	if copied != nil {
		fmt.Fprintf(os.Stderr, "dra: the copy of an earlier operator allows realtime priority, because this one could not be installed: %v\n", copied)
	}
	return hookProgram{path: path}
}

// runOnce runs the program as the runtime does, with a state that names
// no process, so it changes no limit. The program exits with 0 whenever
// it runs, so any error means that it couldn't.
func runOnce(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, realtimeHookTimeout*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, path, allowRealtimeMode)
	command.WaitDelay = time.Second
	command.Stdin = strings.NewReader("{}")
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("running %s %s: %w: %q", path, allowRealtimeMode, err, output)
	}
	return nil
}

// replaceProgram copies the program to path. A container can start at any
// moment and run the hook, so the copy goes to a temporary file that the
// rename puts in place whole. The sync before the rename keeps a power
// loss from leaving an empty file under the final name.
func replaceProgram(program, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := copyProgram(program, tmp); err != nil {
		// A full disk is the likely cause, so leave no partial copy.
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func copyProgram(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	target, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	defer func() { _ = target.Close() }()
	if _, err := io.Copy(target, source); err != nil {
		return err
	}
	// The umask, or a temporary file that already existed, can leave
	// another mode.
	if err := target.Chmod(0o755); err != nil {
		return err
	}
	if err := target.Sync(); err != nil {
		return err
	}
	return target.Close()
}

// sameContent compares two files in small pieces, because the binary is
// a large part of the operator container's memory limit. A file that it
// cannot read counts as different, and the copy then reports the error.
func sameContent(a, b string) bool {
	first, err := os.Open(a)
	if err != nil {
		return false
	}
	defer func() { _ = first.Close() }()
	second, err := os.Open(b)
	if err != nil {
		return false
	}
	defer func() { _ = second.Close() }()

	left, right := bufio.NewReader(first), bufio.NewReader(second)
	for {
		x, errX := left.Peek(left.Size())
		y, errY := right.Peek(right.Size())
		if !bytes.Equal(x, y) || errX != errY {
			return false
		}
		if errX != nil {
			return errX == io.EOF
		}
		_, _ = left.Discard(len(x))
		_, _ = right.Discard(len(y))
	}
}
