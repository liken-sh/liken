package podtls

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"
)

// HandshakeTimeout is how long a client has to complete its handshake.
// A client that sends nothing would otherwise hold its connection and
// its goroutine open until the server stops.
const HandshakeTimeout = 10 * time.Second

// Observer receives the result of each handshake on a listener. A nil
// function is not called.
type Observer struct {
	// Handshake runs after each handshake that completed, with the
	// negotiated version in state.Version and the group in state.CurveID.
	Handshake func(state tls.ConnectionState)
	// Failed runs after each handshake that did not complete, such as
	// one from a client that offers no group of the settings.
	Failed func(err error)
}

// Listen returns a listener whose Accept answers connections whose TLS
// handshake has completed. Each handshake runs on its own goroutine, so
// a slow client does not delay the next one. Each result goes to the
// observer. A connection whose handshake failed is closed and never
// returned. net/http's server completes the handshake of a *tls.Conn
// itself, and does not report a failure to the program, so the listener
// does the handshake first.
func Listen(inner net.Listener, config *tls.Config, observe Observer) net.Listener {
	ctx, cancel := context.WithCancel(context.Background())
	l := &listener{inner: inner, config: config, observe: observe,
		ready: make(chan net.Conn), temporary: make(chan error), failed: make(chan struct{}), ctx: ctx, cancel: cancel}
	l.running.Add(1)
	go l.accept()
	return l
}

type listener struct {
	inner   net.Listener
	config  *tls.Config
	observe Observer
	ready   chan net.Conn
	// temporary carries each temporary error of the inner listener, such
	// as EMFILE, to one Accept. net/http's server waits and calls Accept
	// again after such an error, and the listener keeps accepting.
	temporary chan error
	// failed closes when the inner listener fails, and err is its error.
	failed  chan struct{}
	err     error
	ctx     context.Context
	cancel  context.CancelFunc
	running sync.WaitGroup
	closing sync.Once
}

func (l *listener) accept() {
	defer l.running.Done()
	for {
		conn, err := l.inner.Accept()
		var temporary interface{ Temporary() bool }
		if errors.As(err, &temporary) && temporary.Temporary() {
			select {
			case l.temporary <- err:
				continue
			case <-l.ctx.Done():
				return
			}
		}
		if err != nil {
			l.err = err
			close(l.failed)
			return
		}
		l.running.Add(1)
		go l.handshake(conn)
	}
}

func (l *listener) handshake(conn net.Conn) {
	defer l.running.Done()
	server := tls.Server(conn, l.config)
	ctx, cancel := context.WithTimeout(l.ctx, HandshakeTimeout)
	err := server.HandshakeContext(ctx)
	cancel()
	if err != nil {
		_ = server.Close()
		if l.observe.Failed != nil {
			l.observe.Failed(err)
		}
		return
	}
	if l.observe.Handshake != nil {
		l.observe.Handshake(server.ConnectionState())
	}
	select {
	case l.ready <- server:
	case <-l.ctx.Done():
		_ = server.Close()
	}
}

// Accept answers the next connection whose handshake completed, or the
// next temporary error of the inner listener. After the inner listener
// fails for good, it answers that error.
func (l *listener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.ready:
		return conn, nil
	case err := <-l.temporary:
		return nil, err
	case <-l.failed:
		return nil, l.err
	case <-l.ctx.Done():
		return nil, net.ErrClosed
	}
}

// Close closes the inner listener, ends each handshake in progress, and
// returns after every goroutine of the listener has ended.
func (l *listener) Close() error {
	var err error
	l.closing.Do(func() {
		err = l.inner.Close()
		l.cancel()
		l.running.Wait()
	})
	return err
}

func (l *listener) Addr() net.Addr { return l.inner.Addr() }
