package peers

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"
)

// BenchmarkLoopback measures Send through delivery to the remote owner,
// including the queue, framing and mutual TLS on an established TCP link.
// One outstanding message makes backpressure part of each sample.
func BenchmarkLoopback(b *testing.B) {
	for _, size := range []int{1 << 10, 64 << 10} {
		b.Run(fmt.Sprintf("%dKiB", size>>10), func(b *testing.B) {
			w := newWorld(b, 2)
			a, other := w.agent(0), w.agent(1)
			left, err := net.Listen("tcp", "127.0.0.1:0")
			check(b, err)
			defer left.Close()
			right, err := net.Listen("tcp", "127.0.0.1:0")
			check(b, err)
			defer right.Close()
			loopback := func(agent *agent, local, remote net.Listener) {
				agent.cfg.Listen = func(context.Context, string, string) (net.Listener, error) { return local, nil }
				agent.cfg.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, remote.Addr().String())
				}
				agent.run(b)
			}
			delivered := make(chan int, 1)
			other.cfg.Message = func(ctx context.Context, _ string, body []byte) {
				select {
				case delivered <- len(body):
				case <-ctx.Done():
				}
			}
			loopback(a, left, right)
			loopback(other, right, left)
			defer a.stop()
			defer other.stop()
			equal(b, receive(b, a.events), "n1 hello n1")
			equal(b, receive(b, other.events), "n0 hello n0")
			msg := Message{Body: make([]byte, size)}
			b.SetBytes(int64(size))
			b.ReportAllocs()
			// A deadline bounds the whole sample without allocating a timer per send.
			ctx, cancel := context.WithTimeout(b.Context(), time.Minute)
			defer cancel()
			for b.Loop() {
				if !a.Send("n1", msg) {
					b.Fatal("send failed")
				}
				select {
				case n := <-delivered:
					if n != size {
						b.Fatalf("received %d bytes", n)
					}
				case <-ctx.Done():
					b.Fatal(ctx.Err())
				}
			}
		})
	}
}
