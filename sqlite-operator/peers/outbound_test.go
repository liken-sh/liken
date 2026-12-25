package peers

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// TestAnIdleLinkStays has no edits for longer than a link lives without a sign
// of the other end.
func TestAnIdleLinkStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := newWorld(t, 2).pair()
		for _, c := range []chan string{a.refused, b.refused} {
			for len(c) > 0 {
				<-c // of a dial before the credentials were read
			}
		}
		time.Sleep(10 * idleLimit)
		synctest.Wait()
		for _, c := range []chan string{a.events, b.events, a.refused, b.refused} {
			if len(c) > 0 {
				t.Errorf("got %q", <-c)
			}
		}
		equal(t, a.Send("n1", Message{Body: []byte("after")}), true)
		equal(t, receive(t, b.events), "n0 after")
	})
}

// server answers the dials to n1 with a certificate of the CA, and gives each
// connection after its hello to the test.
func (w *world) server(id podcertificates.Leaf) <-chan *tls.Conn {
	t := w.t
	credentials := w.ca.Credentials(t, id)
	pair, err := tls.X509KeyPair(credentials, credentials)
	check(t, err)
	l := &listener{accept: make(chan net.Conn), closed: make(chan struct{})}
	w.net.route("192.0.2.2:8443", l)
	greeted := make(chan *tls.Conn, 64)
	go func() {
		for {
			raw, err := l.Accept()
			if err != nil {
				return
			}
			c := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAnyClientCert})
			if kind, _, err := readFrame(c); err != nil || kind != greeting {
				raw.Close()
				continue
			}
			greeted <- c
		}
	}()
	t.Cleanup(func() { l.Close() })
	return greeted
}

// TestADialedNodeIsAnother has a pod with the name of the node in its
// certificate, and another service account.
func TestADialedNodeIsAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		id := leaf("n1")
		id.URI += "x"
		greeted := w.server(id)
		a := w.agent(0)
		a.start(t)
		equal(t, receive(t, a.refused), "InvalidIdentity")
		equal(t, a.up("n1"), false)
		equal(t, len(greeted), 0) // It says nothing about its copies.
	})
}

func TestADialedNodeAnswersWrong(t *testing.T) {
	for _, test := range []struct {
		name string
		do   func(*tls.Conn) error
	}{
		{"another frame in place of the acceptance", func(c *tls.Conn) error { return writeFrame(c, data, nil) }},
		{"nothing after the acceptance", func(c *tls.Conn) error { return writeFrame(c, pulse, nil) }},
		{"another frame later", func(c *tls.Conn) error { return errors.Join(writeFrame(c, pulse, nil), writeFrame(c, data, nil)) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, 2)
				greeted := w.server(leaf("n1"))
				a := w.agent(0)
				a.start(t)
				first := receive(t, greeted)
				check(t, test.do(first))
				receive(t, greeted) // It dials again.
				synctest.Wait()
				_, err := first.Read(make([]byte, 1))
				equal(t, err != nil, true)
			})
		})
	}
}

// TestTooManyHandshakes has callers that connect and say nothing.
func TestTooManyHandshakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		a.start(t)
		for range 65 {
			c, err := w.net.dial(t.Context(), "tcp", "192.0.2.1:8443")
			check(t, err)
			defer c.Close()
		}
		equal(t, receive(t, a.refused), "TooManyHandshakes")
		time.Sleep(handshakeLimit)
		synctest.Wait()
		w.connect("hi") // The others did not keep their places.
		equal(t, receive(t, a.events), "n1 hi")
	})
}

func TestThePortIsTaken(t *testing.T) {
	a := newWorld(t, 2).agent(0)
	a.cfg.Listen = func(context.Context, string, string) (net.Listener, error) { return nil, unix.EADDRINUSE }
	equal(t, errors.Is(a.Run(t.Context()), unix.EADDRINUSE), true)
}

func TestTheListenerEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newWorld(t, 2).agent(0)
		done := make(chan error, 1)
		go func() { done <- a.Run(t.Context()) }()
		synctest.Wait()
		a.listener.Close()
		equal(t, errors.Is(receive(t, done), net.ErrClosed), true)
	})
}

// TestTheKernelEndsADeadLink reads what the kernel has for a real socket.
func TestTheKernelEndsADeadLink(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	defer l.Close()
	c, err := net.DialTimeout("tcp", l.Addr().String(), time.Second)
	check(t, err)
	defer c.Close()
	check(t, configure(c))
	raw, err := c.(*net.TCPConn).SyscallConn()
	check(t, err)
	check(t, raw.Control(func(fd uintptr) {
		for option, want := range map[int]int{unix.TCP_USER_TIMEOUT: 30_000, unix.TCP_KEEPIDLE: 10, unix.TCP_KEEPINTVL: 5, unix.TCP_KEEPCNT: 3} {
			got, err := unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, option)
			check(t, err)
			equal(t, got, want)
		}
	}))
	c.Close()
	equal(t, configure(c) != nil, true)
}
