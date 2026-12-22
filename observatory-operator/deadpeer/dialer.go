// Package deadpeer dials TCP connections that end soon after the peer's
// machine dies.
//
// A machine that loses power or its network sends no FIN or RST, so a
// connection to it stays open with nothing on it. Neither INDI nor PHD2
// has a heartbeat, so only the client's kernel can notice. The kernel
// has two ways to notice, and each covers a case that the other misses:
//
//   - Keep-alive probes ask a silent peer for an answer. The kernel sends
//     none while data that the program wrote waits for an acknowledgment.
//   - TCP_USER_TIMEOUT limits how long written data waits for its
//     acknowledgment. Without it, a command to a dead machine is sent
//     again until the limit of net.ipv4.tcp_retries2, which is many
//     minutes.
//
// The kernel of a living machine answers both, also while the program on
// it is blocked and reads nothing. So a driver that is busy for a long
// time keeps its connection, and so does a slow transfer to the client.
//
// TCP_USER_TIMEOUT has one more effect. When the peer's program reads so
// little that its receive buffer is full, and more data waits here, the
// kernel ends the connection after the same time. The clients of this
// package accept that. Their commands are small, so a full buffer means
// a server that left a long queue of commands unread, and the clients
// already give up on a write that such a server blocks.
package deadpeer

import (
	"net"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Limit is how long a peer can be silent before the connection to it
// ends. A shorter limit would also cut off a machine or a network that
// pauses for some seconds. While the limit runs, a dome that should close
// for rain can't, so a longer one is worse.
//
// While a command waits, a pause shorter than Limit can end the
// connection too, because the kernel doubles the time between its
// retries, and the last one before Limit can fall inside the pause. The
// callers dial again and read the whole state again.
const Limit = 25 * time.Second

// The kernel compares Limit with the time since the peer's last packet
// only when a probe is due, and it ignores the number of probes while
// TCP_USER_TIMEOUT is set. So the times of the probes must add up to
// Limit. probes is set for a kernel that does not use TCP_USER_TIMEOUT
// here.
const (
	probeAfter = 10 * time.Second
	probeEvery = 5 * time.Second
	probes     = int((Limit - probeAfter) / probeEvery)
)

// Dialer returns a dialer whose connections end about Limit after the
// peer's machine stops answering. A command that is sent to a silent
// peer starts the limit again, because the kernel then counts from that
// command. timeout limits the dial itself.
func Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{
		Timeout: timeout,
		KeepAliveConfig: net.KeepAliveConfig{
			Enable: true, Idle: probeAfter, Interval: probeEvery, Count: probes,
		},
		Control: limitUnacknowledged,
	}
}

func limitUnacknowledged(_, _ string, conn syscall.RawConn) error {
	var failed error
	err := conn.Control(func(fd uintptr) {
		failed = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, int(Limit.Milliseconds()))
	})
	if err != nil {
		return err
	}
	return failed
}
