package deadpeer

import (
	"net"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The test reads the options back from a connected socket, because Go
// sets the keep-alive only after the dial. What the kernel does with
// them needs a peer that disappears, so no test here covers it.
func TestADialedSocketHasTheLimits(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	conn, err := Dialer(10*time.Second).DialContext(t.Context(), "tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	raw, err := conn.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name          string
		level, option int
		want          int
	}{
		{"SO_KEEPALIVE", unix.SOL_SOCKET, unix.SO_KEEPALIVE, 1},
		{"TCP_KEEPIDLE in seconds", unix.IPPROTO_TCP, unix.TCP_KEEPIDLE, 10},
		{"TCP_KEEPINTVL in seconds", unix.IPPROTO_TCP, unix.TCP_KEEPINTVL, 5},
		{"TCP_KEEPCNT", unix.IPPROTO_TCP, unix.TCP_KEEPCNT, 3},
		{"TCP_USER_TIMEOUT in milliseconds", unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, 25000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got int
			var failed error
			if err := raw.Control(func(fd uintptr) { got, failed = unix.GetsockoptInt(int(fd), c.level, c.option) }); err != nil {
				t.Fatal(err)
			}
			if failed != nil || got != c.want {
				t.Errorf("%s = %d (%v), want %d", c.name, got, failed, c.want)
			}
		})
	}
}
