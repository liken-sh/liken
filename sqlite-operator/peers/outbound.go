package peers

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"time"
)

func (p *link) run() {
	delay := 200 * time.Millisecond
	for attempt := 0; p.ctx.Err() == nil; attempt++ {
		// Missing credentials can only be repaired by a projection event.
		if p.credentials.Load() == nil {
			select {
			case <-p.ctx.Done():
				return
			case <-p.changed:
				continue
			}
		}
		p.mu.Lock()
		select {
		case <-p.changed:
			delay = 200 * time.Millisecond
			attempt = 0
		default:
		}
		addresses := p.member.Addresses
		address := addresses[attempt%len(addresses)]
		ctx, cancel := context.WithCancel(p.ctx)
		p.interrupt = cancel
		p.mu.Unlock()

		err := p.connect(ctx, net.JoinHostPort(address, "8443"))
		cancel()
		p.mu.Lock()
		p.interrupt = nil
		live := p.live
		if live {
			if !p.gap {
				p.lose()
			}
			p.live = false
		}
		p.mu.Unlock()
		if live {
			if o := p.cfg.Observer; o != nil {
				o.Link(p.node, false)
			}
			delay = 200 * time.Millisecond
		}
		if p.ctx.Err() != nil {
			return
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Debug("Connecting to peer", "node", p.node, "error", err)
		}
		// Jitter retries so a partition ending does not synchronize all
		// handshakes. A changed address bypasses even the longest retry.
		timer := time.NewTimer(delay/2 + rand.N(delay/2))
		delay = min(delay*2, 15*time.Second)
		select {
		case <-p.ctx.Done():
			timer.Stop()
			return
		case <-p.changed:
			timer.Stop()
			delay = 200 * time.Millisecond
			attempt = -1
		case <-timer.C:
		}
	}
}

func (p *link) connect(ctx context.Context, address string) error {
	id, reason := p.usable()
	if id == nil {
		return fmt.Errorf("waiting for peer credentials: %s", reason)
	}
	dial, cancel := context.WithTimeout(ctx, handshakeLimit)
	defer cancel()
	raw, err := p.cfg.Dial(dial, "tcp", address)
	if err != nil {
		return err
	}
	defer raw.Close()
	if err = configure(raw); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	conn := tls.Client(raw, id.client(p.node))
	if err = conn.SetDeadline(time.Now().Add(handshakeLimit)); err != nil {
		return err
	}
	if err = conn.HandshakeContext(dial); err != nil {
		return err
	}
	leaf := conn.ConnectionState().PeerCertificates[0]
	if node, err := p.nodeOf(leaf); err != nil || node != p.node {
		p.refuse("InvalidIdentity")
		return errors.New("peer identity does not match dialed node")
	}
	active, end := id.until(ctx, leaf)
	defer end()
	closeAtExpiry := context.AfterFunc(active, func() { raw.Close() })
	defer closeAtExpiry()
	var hello []byte
	if err = p.notify(active, func(ctx context.Context) { hello = p.cfg.Hello(ctx, p.node) }); err != nil {
		return err
	}
	if err = writeFrame(conn, greeting, hello); err != nil {
		return err
	}
	// A TLS 1.3 client can finish before the server checks its leaf.
	// Require the server's acceptance before declaring the link up.
	if err = readPulse(conn); err != nil {
		return err
	}
	p.mu.Lock()
	if active.Err() != nil {
		p.mu.Unlock()
		return active.Err()
	}
	p.live, p.gap = true, false
	p.mu.Unlock()
	p.count(header+len(hello), header)
	if o := p.cfg.Observer; o != nil {
		o.Link(p.node, true)
	}
	if err = p.notify(active, func(ctx context.Context) { p.cfg.Accepted(ctx, p.node) }); err != nil {
		return err
	}

	// Read the reverse direction even when idle, so FIN and replacement
	// interrupt a blocked writer without waiting for another Send.
	done := make(chan error, 1)
	go func() {
		err := p.responses(conn)
		end()
		done <- err
	}()
	err = p.write(active, conn)
	end()
	raw.Close()
	select {
	case readErr := <-done:
		if errors.Is(err, context.Canceled) {
			return readErr
		}
		return err
	case <-time.After(handshakeLimit):
		return errors.New("peer reader did not stop after close")
	}
}

func readPulse(c net.Conn) error {
	kind, _, err := readFrame(c)
	if err == nil && kind != pulse {
		return invalidFrame
	}
	return err
}

func (p *link) responses(c net.Conn) error {
	for {
		if err := c.SetReadDeadline(time.Now().Add(idleLimit)); err != nil {
			return err
		}
		if err := readPulse(c); err != nil {
			return err
		}
		p.count(0, header)
	}
}

func (p *link) write(ctx context.Context, c net.Conn) error {
	// A heartbeat proves that both directions work even with no edits.
	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	for ctx.Err() == nil {
		var b []byte
		kind := data
		select {
		case <-tick.C:
			kind = pulse
		default:
			p.mu.Lock()
			if ctx.Err() != nil {
				p.mu.Unlock()
				return ctx.Err()
			}
			n := p.q.bytes
			if n != 0 {
				b = p.q.take()
				signal(p.report)
			}
			p.mu.Unlock()
			if n == 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-p.wake:
					continue
				case <-tick.C:
					kind = pulse
				}
			}
		}
		if err := c.SetWriteDeadline(time.Now().Add(idleLimit)); err != nil {
			return err
		}
		if err := writeFrame(c, kind, b); err != nil {
			return err
		}
		p.count(header+len(b), 0)
	}
	return ctx.Err()
}
