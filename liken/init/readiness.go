package main

// k3s reports that it is ready with the service readiness protocol of
// systemd (sd_notify(3)): it sends a datagram with the line READY=1 to
// the Unix socket that NOTIFY_SOCKET names. A server sends it when its
// etcd member and its API server are ready
// (pkg/cli/server/server.go in k3s), and an agent when its kubelet and
// its network run and the API server is ready (pkg/agent/run.go). So
// init learns that k3s serves from k3s itself, and needs no probe and
// no timer.
//
// The socket has SO_PASSCRED, so the kernel adds the sender's pid to
// each datagram. The supervisor accepts READY=1 only from the pid of
// the k3s that it runs at that moment. k3s clears NOTIFY_SOCKET after
// it reads it, but a process that k3s starts before then inherits the
// variable.
//
// k3s sends READY=1 before it is ready when its configuration sets
// `log`. It then starts itself again as a child to write the log file,
// and the parent notifies for the child (pkg/cli/cmds/log_linux.go).
// liken sets no `log` key, and a test checks that the configuration
// files have none.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// k3sNotifySocket is the path that NOTIFY_SOCKET names for k3s.
const k3sNotifySocket = "/run/liken/k3s-notify.sock"

// openNotifySocket binds the notify socket at path. It removes a
// socket file that an earlier bind left, because a bind to an existing
// path fails.
func openNotifySocket(path string) (int, error) {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("creating the notify socket: %w", err)
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_PASSCRED, 1); err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("setting SO_PASSCRED on the notify socket: %w", err)
	}
	_ = os.Remove(path)
	if err := unix.Bind(fd, &unix.SockaddrUnix{Name: path}); err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("binding the notify socket %s: %w", path, err)
	}
	return fd, nil
}

// readNotifications reads the notify socket until ctx ends, and sends
// on ready the pid of each sender of READY=1. The send blocks until
// the supervisor receives it, so no READY=1 is dropped. Datagrams that
// arrive during the send wait in the socket's queue. When a read
// fails, readNotifications returns the error, and the machine plane
// runs it again on the same socket. It closes fd only when ctx ends.
func readNotifications(ctx context.Context, fd int, ready chan<- int) error {
	// A shutdown of the socket ends a blocked read when ctx ends.
	shut := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = shutdownNotifySocket(fd)
		close(shut)
	})
	defer stop()
	// The close waits for the shutdown. The kernel gives a closed
	// descriptor's number to the next file that init opens, so a
	// shutdown after the close could shut down that file.
	closeSocket := func() {
		if !stop() {
			<-shut
		}
		_ = closeNotifySocket(fd)
	}
	buf := make([]byte, 4096)
	oob := make([]byte, unix.CmsgSpace(unix.SizeofUcred))
	for {
		n, oobn, _, _, err := unix.Recvmsg(fd, buf, oob, 0)
		if ctx.Err() != nil {
			closeSocket()
			return nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return fmt.Errorf("reading the notify socket: %w", err)
		}
		pid, ok := readySender(buf[:n], oob[:oobn])
		if !ok {
			continue
		}
		select {
		case ready <- pid:
		case <-ctx.Done():
			closeSocket()
			return nil
		}
	}
}

// The calls that end the notify socket. Tests replace them to check
// their order.
var (
	shutdownNotifySocket = func(fd int) error { return unix.Shutdown(fd, unix.SHUT_RDWR) }
	closeNotifySocket    = unix.Close
)

// readySender returns the sender's pid when the datagram has the line
// READY=1. A datagram has one assignment on each line, and can carry
// others, such as STATUS=.
func readySender(msg, oob []byte) (int, bool) {
	ready := false
	for line := range bytes.SplitSeq(msg, []byte("\n")) {
		ready = ready || string(line) == "READY=1"
	}
	if !ready {
		return 0, false
	}
	messages, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return 0, false
	}
	for _, m := range messages {
		if cred, err := unix.ParseUnixCredentials(&m); err == nil {
			return int(cred.Pid), true
		}
	}
	return 0, false
}
