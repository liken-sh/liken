package behringer

import (
	"context"
	"fmt"
	"net"
)

// open dials the mixer, for at most dialTimeout.
func open(ctx context.Context, dial func(ctx context.Context, network, address string) (net.Conn, error), address string) (net.Conn, error) {
	dialing, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := dial(dialing, "udp", address)
	if err != nil {
		return nil, fmt.Errorf("opening a connection to %s: %w", address, cause(err))
	}
	return conn, nil
}

// receiver reads a connection on a goroutine of its own, so its user can
// wait for a packet and for a timer at once.
type receiver struct {
	conn    net.Conn
	packets chan []byte
	// failed gets the error of the read that ended the receiver, and is
	// closed when the goroutine ends.
	failed  chan error
	stopped chan struct{}
}

func receive(conn net.Conn) *receiver {
	r := &receiver{conn: conn, packets: make(chan []byte), failed: make(chan error, 1), stopped: make(chan struct{})}
	go func() {
		defer close(r.failed)
		// A UDP read returns one datagram and drops what doesn't fit.
		// Every packet that this package asks for is far smaller than
		// this.
		buffer := make([]byte, 8192)
		for {
			n, err := conn.Read(buffer)
			if err != nil {
				r.failed <- err
				return
			}
			select {
			case r.packets <- append([]byte(nil), buffer[:n]...):
			case <-r.stopped:
				return
			}
		}
	}()
	return r
}

// stop closes the connection, and returns when the goroutine has ended.
// It is blocked in a read, which the close of the connection ends, or in
// a send to packets, which the close of stopped ends.
func (r *receiver) stop() {
	_ = r.conn.Close()
	close(r.stopped)
	for range r.failed {
	}
}
