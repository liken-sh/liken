package notifytest

import (
	"errors"
	"net"
	"sync"
	"time"
)

// pipeEnd is one end of a connection in memory whose sides close one by one,
// as those of a Unix socket do. A net.Pipe has only one side, so this has two
// of them.
type pipeEnd struct {
	net.Conn // reads
	out      net.Conn
	closed   chan struct{}
	peer     <-chan struct{} // closed with the other end
	once     *sync.Once
}

func newPipe() (near, far pipeEnd) {
	nearIn, farOut := net.Pipe()
	farIn, nearOut := net.Pipe()
	nearClosed, farClosed := make(chan struct{}), make(chan struct{})
	return pipeEnd{nearIn, nearOut, nearClosed, farClosed, new(sync.Once)},
		pipeEnd{farIn, farOut, farClosed, nearClosed, new(sync.Once)}
}

func (p pipeEnd) Write(b []byte) (int, error) { return p.out.Write(b) }

// CloseWrite ends the reads of the other end, and this end can still read.
func (p pipeEnd) CloseWrite() error { return p.out.Close() }

func (p pipeEnd) Close() error {
	p.once.Do(func() { close(p.closed) })
	return errors.Join(p.out.Close(), p.Conn.Close())
}

func (p pipeEnd) SetWriteDeadline(t time.Time) error { return p.out.SetWriteDeadline(t) }

func (p pipeEnd) SetDeadline(t time.Time) error {
	return errors.Join(p.Conn.SetReadDeadline(t), p.out.SetWriteDeadline(t))
}

// hangUp returns when one of the ends is closed, and not only a side of it.
func (p pipeEnd) hangUp() {
	select {
	case <-p.closed:
	case <-p.peer:
	}
}
