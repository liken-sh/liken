package peers

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"time"
)

func (m *Mesh) accept(ctx context.Context, l net.Listener) error {
	// Bound simultaneous handshakes and unauthenticated buffers. Once
	// admitted a connection is bounded by membership instead.
	slots := make(chan struct{}, 64)
	for {
		raw, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case slots <- struct{}{}:
			m.workers.Go(func() {
				defer raw.Close()
				stop := context.AfterFunc(ctx, func() { raw.Close() })
				defer stop()
				p, conn, end, reason := m.authenticate(ctx, raw)
				<-slots
				if reason != "" {
					m.refuse(reason)
					return
				}
				defer end()
				if err := p.receive(conn); err != nil {
					switch {
					case errors.Is(err, os.ErrDeadlineExceeded):
						m.refuse("ReadTimeout")
					case errors.Is(err, invalidFrame), errors.Is(err, io.ErrUnexpectedEOF):
						m.refuse("InvalidFrame")
					}
				}
			})
		default:
			raw.Close()
			m.refuse("TooManyHandshakes")
		}
	}
}

type stream struct {
	*tls.Conn
	ctx context.Context
}

func (m *Mesh) authenticate(ctx context.Context, raw net.Conn) (*link, stream, context.CancelFunc, string) {
	id, reason := m.usable()
	if id == nil {
		return nil, stream{}, nil, reason
	}
	if configure(raw) != nil || raw.SetDeadline(time.Now().Add(handshakeLimit)) != nil {
		return nil, stream{}, nil, "SocketFailed"
	}
	c := tls.Server(raw, id.server())
	if err := c.HandshakeContext(ctx); err != nil {
		return nil, stream{}, nil, "HandshakeFailed"
	}
	leaf := c.ConnectionState().PeerCertificates[0]
	node, err := m.nodeOf(leaf)
	if err != nil {
		return nil, stream{}, nil, "InvalidIdentity"
	}
	p := m.lookup(node)
	if p == nil {
		return nil, stream{}, nil, "NotMember"
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return nil, stream{}, nil, "NotMember"
	}
	if p.inbound != nil {
		p.inbound()
	}
	active, end := id.until(p.ctx, leaf)
	p.inbound = end
	context.AfterFunc(active, func() { raw.Close() })
	return p, stream{c, active}, end, ""
}

func (p *link) receive(c stream) error {
	first := true
	for c.ctx.Err() == nil {
		if !first {
			if err := c.SetReadDeadline(time.Now().Add(idleLimit)); err != nil {
				return err
			}
		}
		kind, body, err := readFrame(c)
		if err != nil {
			return err
		}
		p.count(0, header+len(body))
		if first != (kind == greeting) {
			return invalidFrame
		}
		if first || kind == pulse {
			if err = c.SetWriteDeadline(time.Now().Add(handshakeLimit)); err != nil {
				return err
			}
			if err = writeFrame(c, pulse, nil); err != nil {
				return err
			}
			p.count(header, 0)
		}
		if kind != pulse {
			err = p.notify(c.ctx, func(ctx context.Context) {
				if first {
					p.cfg.Connected(ctx, p.node, body)
				} else {
					p.cfg.Message(ctx, p.node, body)
				}
			})
			if err != nil {
				return err
			}
		}
		first = false
	}
	return c.ctx.Err()
}
