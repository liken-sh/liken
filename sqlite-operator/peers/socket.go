package peers

import (
	"net"
	"time"

	"golang.org/x/sys/unix"
)

const (
	handshakeLimit = 5 * time.Second
	heartbeat      = 10 * time.Second
	idleLimit      = 3 * heartbeat
)

// Keepalive finds a dead idle peer and USER_TIMEOUT bounds how long
// data can remain unacknowledged on a stalled TCP connection.
func configure(c net.Conn) error {
	tcp, ok := c.(*net.TCPConn)
	if !ok {
		return nil
	}
	if err := tcp.SetKeepAliveConfig(net.KeepAliveConfig{Enable: true, Idle: heartbeat, Interval: 5 * time.Second, Count: 3}); err != nil {
		return err
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return err
	}
	var setErr error
	if err := raw.Control(func(fd uintptr) {
		setErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, int(idleLimit.Milliseconds()))
	}); err != nil {
		return err
	}
	return setErr
}
