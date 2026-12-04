package main

// The reloader runs beside Mosquitto in each broker's pod. The kubelet
// renews the broker's certificate before it expires, and writes the new
// files into the projected volume by renaming the volume's ..data link.
// It writes a changed Secret of bridges into its volume the same way.
// Mosquitto reads its certificate, its key, and its bridges again on
// SIGHUP, and not on its own. So the reloader watches each volume's
// directory with inotify, and sends SIGHUP to the mosquitto process
// after each rename.
//
// The reloader opens the watches first, and then looks once: when a
// ..data link changed after Mosquitto started, a change happened while
// no reloader watched, and the reloader sends SIGHUP at once. A queue
// overflow means that events were lost, so it sends SIGHUP then too. A
// SIGHUP that changes nothing costs Mosquitto one read of its files.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// reloadCommand is the argument that runs the binary as the reloader.
const reloadCommand = "reload"

// dataLink is the link that the kubelet renames to publish a new
// version of a projected volume's files.
const dataLink = "..data"

// mosquittoProcess is the name of Mosquitto's process in /proc.
const mosquittoProcess = "mosquitto"

func runReload(stderr io.Writer, args []string) int {
	if len(args) == 0 {
		fmt.Fprintf(stderr, "usage: mqtt-operator %s <directory of a volume>...\n", reloadCommand)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	log := func(line string) { fmt.Fprintf(stderr, "mqtt-operator reload: %s\n", line) }
	err := reloadOnRenewal(ctx, args, "/proc", log, func() {})
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(stderr, "mqtt-operator reload: %v\n", err)
		return 1
	}
	return 0
}

// reloadOnRenewal watches each directory until ctx ends, and signals
// each mosquitto process under proc after each change. It calls
// watching once the watches are open.
func reloadOnRenewal(ctx context.Context, dirs []string, proc string, log func(string), watching func()) error {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return fmt.Errorf("opening an inotify instance: %w", err)
	}
	// A nonblocking descriptor in an os.File uses Go's poller, so Close
	// ends a Read that waits.
	events := os.NewFile(uintptr(fd), "inotify")
	defer events.Close()
	watched := map[int32]string{}
	for _, dir := range dirs {
		descriptor, err := syscall.InotifyAddWatch(fd, dir, syscall.IN_MOVED_TO|syscall.IN_CREATE)
		if err != nil {
			return fmt.Errorf("watching %s: %w", dir, err)
		}
		watched[int32(descriptor)] = dir
	}
	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-ctx.Done():
			events.Close()
		case <-stopped:
		}
	}()

	watching()
	for _, dir := range dirs {
		if renewedSinceStart(dir, proc) {
			signalMosquitto(proc, "the kubelet wrote "+dir+" after Mosquitto started", log)
			break
		}
	}
	buffer := make([]byte, 64*(syscall.SizeofInotifyEvent+syscall.NAME_MAX+1))
	for {
		n, err := events.Read(buffer)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("reading the inotify events of %s: %w", strings.Join(dirs, " and "), err)
		}
		if reason := renewal(buffer[:n], watched); reason != "" {
			signalMosquitto(proc, reason, log)
		}
	}
}

// renewal answers why the events call for a reload, or "" when none
// does. watched names the directory of each watch descriptor.
func renewal(buffer []byte, watched map[int32]string) string {
	for offset := 0; offset+syscall.SizeofInotifyEvent <= len(buffer); {
		event := (*syscall.InotifyEvent)(unsafe.Pointer(&buffer[offset]))
		nameStart := offset + syscall.SizeofInotifyEvent
		nameEnd := min(nameStart+int(event.Len), len(buffer))
		name := strings.TrimRight(string(buffer[nameStart:nameEnd]), "\x00")
		offset = nameEnd
		if event.Mask&syscall.IN_Q_OVERFLOW != 0 {
			return "the inotify queue overflowed, so a renewal may have been lost"
		}
		if name == dataLink {
			return "the kubelet wrote a new version of " + watched[event.Wd]
		}
	}
	return ""
}

// renewedSinceStart reports whether the ..data link is newer than every
// mosquitto process. The kernel sets the times of a process's directory
// under /proc when the process starts.
func renewedSinceStart(dir, proc string) bool {
	link, err := os.Lstat(filepath.Join(dir, dataLink))
	if err != nil {
		return false
	}
	pids := mosquittoPIDs(proc)
	for _, pid := range pids {
		started, err := os.Stat(filepath.Join(proc, strconv.Itoa(pid)))
		if err != nil || !link.ModTime().After(started.ModTime()) {
			return false
		}
	}
	return len(pids) > 0
}

// mosquittoPIDs lists the processes named mosquitto. The pod shares one
// process namespace, so the reloader sees Mosquitto's process.
func mosquittoPIDs(proc string) []int {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil
	}
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		name, err := os.ReadFile(filepath.Join(proc, entry.Name(), "comm"))
		if err == nil && strings.TrimSpace(string(name)) == mosquittoProcess {
			pids = append(pids, pid)
		}
	}
	return pids
}

// signalMosquitto sends SIGHUP to each mosquitto process. os.FindProcess
// opens a pidfd, so a pid that a new process took after Mosquitto exited
// does not receive the signal.
func signalMosquitto(proc, reason string, log func(string)) {
	pids := mosquittoPIDs(proc)
	if len(pids) == 0 {
		log("found no mosquitto process to signal after " + reason)
		return
	}
	for _, pid := range pids {
		err := sendHangup(pid)
		if errors.Is(err, os.ErrProcessDone) {
			continue
		}
		if err != nil {
			log(fmt.Sprintf("sending SIGHUP to mosquitto (pid %d) after %s: %v", pid, reason, err))
			continue
		}
		log(fmt.Sprintf("sent SIGHUP to mosquitto (pid %d) because %s", pid, reason))
	}
}

// sendHangup signals one process. Tests replace it.
var sendHangup = func(pid int) error {
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return process.Signal(syscall.SIGHUP)
}
