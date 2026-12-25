// Package peers carries opaque messages on one outgoing TLS link per
// other node. Send copies the body and never waits for a socket, queue
// space or owner code. A true result means queued.
//
// Each direction begins with the sender's Hello. Connected delivers that
// hello before any Message on the stream. Callbacks for one node run
// serially, including across replacement connections. A replacement can
// discard unread bytes, but no old message follows the new hello.
// Different nodes can call the owner concurrently.
//
// Delivery is FIFO within each of two lanes. Mark independent fill batches
// Bulk to let edits pass them. Keep dependent messages, including a push
// and its final marker, in the same lane. Lost reports that the outgoing
// link ended and that queued messages are gone, before later callbacks or
// transmissions. Accepted reports that a peer accepted a new hello, which
// ends the gap. The owner reconciles on Lost, Accepted and Connected. There
// is no replay or ordering between opposite directions.
package peers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/sqlite-operator/watchdir"
)

// Observer implementations must be concurrency safe and return promptly.
// Link reports outgoing links. Bytes counts sent and received frame bytes,
// Queue reports current queued bytes, and LeafExpires gives the absolute
// time so a scrape can compute remaining lifetime without a ticker.
type Observer interface {
	Link(node string, connected bool)
	Bytes(node string, sent, received int)
	Queue(node string, bytes int)
	Refused(reason string)
	LeafExpires(time.Time)
}

// Config supplies the identity and owner of one node. Use informer.InCluster
// for Client. Callbacks may call Send and Members and must honor cancellation.
// Listen and Dial default to TCP on port 8443.
type Config struct {
	Node, Namespace string
	Client          dynamic.Interface
	// StateDir has the saved list of the peers. TLSDir has the projections
	// credentials.pem and ca.pem.
	StateDir, TLSDir string
	// QueueBytes limits queued wire bytes per node and flow across both
	// lanes. Zero selects 4 MiB. One additional frame may be in flight.
	QueueBytes int
	Listen     func(context.Context, string, string) (net.Listener, error)
	Dial       func(context.Context, string, string) (net.Conn, error)
	Observer   Observer
	// Hello supplies at most MaxBody bytes for each outgoing stream.
	Hello func(context.Context, string) []byte
	// Connected and Message take ownership of their input buffers.
	Connected func(context.Context, string, []byte)
	Message   func(context.Context, string, []byte)
	// Members runs after the list was read from the disk, and after it
	// changed. It is optional.
	Members func()
	// Accepted and Lost report the two ends of an outgoing link.
	Accepted func(context.Context, string)
	Lost     func(context.Context, string)
}

// Mesh owns the workers and the watch of a single agent.
type Mesh struct {
	cfg         Config
	watchFiles  func(context.Context, string, func()) error
	credentials atomic.Pointer[identity]
	workers     sync.WaitGroup
	mu          sync.RWMutex
	members     []Member
	known       bool // whether members comes from a list that was read
	links       map[string]*link
	listed      atomic.Bool
}

// New constructs a mesh without starting goroutines or opening sockets.
func New(c Config) (*Mesh, error) {
	if c.Listen == nil {
		c.Listen = (&net.ListenConfig{}).Listen
	}
	if c.Dial == nil {
		c.Dial = (&net.Dialer{}).DialContext
	}
	if c.QueueBytes == 0 {
		c.QueueBytes = 4 << 20
	}
	if c.QueueBytes < header {
		return nil, fmt.Errorf("peer queue has %d bytes, need at least %d", c.QueueBytes, header)
	}
	return &Mesh{cfg: c, watchFiles: watchdir.Run, links: map[string]*link{}}, nil
}

// Ready reports whether the watch has read the list of the peers once. The port
// listens before the watch starts. Later the links go on with that list through
// an outage of the API server.
func (m *Mesh) Ready() bool { return m.listed.Load() }

// Known reports whether Members comes from a list that was really read, from the
// disk or from the API server. Without one, Members has nobody, and that says
// nothing about who is there. Config.Members runs when this becomes true.
func (m *Mesh) Known() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.known
}

func (m *Mesh) refuse(reason string) {
	if o := m.cfg.Observer; o != nil {
		o.Refused(reason)
	}
}

// Run starts once. A canceled context closes the listener and all links.
// A missing or expired leaf leaves discovery running.
func (m *Mesh) Run(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	listener, err := m.cfg.Listen(ctx, "tcp", ":8443")
	if err != nil {
		return fmt.Errorf("listening for peers: %w", err)
	}
	stopped := make(chan error, 3)
	m.workers.Go(func() { stopped <- m.certificates(ctx) })
	m.workers.Go(func() { stopped <- m.discovery(ctx) })
	m.workers.Go(func() { stopped <- m.accept(ctx, listener) })
	select {
	case <-ctx.Done():
	case err = <-stopped:
	}
	cancel()
	listener.Close()
	done := make(chan struct{})
	go func() { m.workers.Wait(); close(done) }()
	// A refused streaming list can leave the reflector in its final
	// backoff for up to one minute, even after cancellation.
	select {
	case <-done:
		return err
	case <-time.After(75 * time.Second):
		return errors.New("stopping peer links took more than 75 seconds")
	}
}
