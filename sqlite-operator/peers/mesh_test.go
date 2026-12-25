package peers

import (
	"context"
	"fmt"
	"net"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

type listener struct {
	accept chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.accept:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *listener) Addr() net.Addr { return &net.TCPAddr{} }

func (l *listener) Close() error { l.once.Do(func() { close(l.closed) }); return nil }

// A partition closes open pipes and refuses new dials to the address.
type network struct {
	mu          sync.Mutex
	listeners   map[string]*listener
	connections map[string][]net.Conn
}

func (n *network) route(address string, l *listener) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.listeners[address] = l
	for _, c := range n.connections[address] {
		c.Close()
	}
	delete(n.connections, address)
}

func (n *network) dial(ctx context.Context, _, addr string) (net.Conn, error) {
	n.mu.Lock()
	l := n.listeners[addr]
	if l == nil {
		n.mu.Unlock()
		return nil, syscall.ECONNREFUSED
	}
	a, b := net.Pipe()
	n.connections[addr] = append(n.connections[addr], a)
	n.mu.Unlock()
	select {
	case l.accept <- b:
		return a, nil
	case <-l.closed:
	case <-ctx.Done():
	}
	a.Close()
	b.Close()
	return nil, net.ErrClosed
}

type world struct {
	t       testing.TB
	ca      *podcertificatestest.CA
	net     *network
	members []Member
}

func newWorld(t testing.TB, count int) *world {
	w := &world{
		t: t, ca: podcertificatestest.NewCA(t, podcertificates.ECDSAP384),
		net: &network{listeners: map[string]*listener{}, connections: map[string][]net.Conn{}},
	}
	for i := range count {
		w.members = append(w.members, Member{Node: fmt.Sprintf("n%d", i), PodUID: fmt.Sprintf("uid-%d", i), Addresses: []string{fmt.Sprintf("192.0.2.%d", i+1)}})
	}
	return w
}

type agent struct {
	*Mesh
	*listener
	*observations
	api     *apiservertest.Server
	changes chan string
	files   chan struct{}
	events  chan string
	stop    func()
}

func (w *world) agent(i int) *agent {
	t := w.t
	a := &agent{
		listener:     &listener{accept: make(chan net.Conn), closed: make(chan struct{})},
		observations: newObservations(),
		changes:      make(chan string, 8), files: make(chan struct{}, 1), events: make(chan string, 128),
	}
	a.api = apiservertest.Start(t, a.watch(t, w.members))
	client, err := informer.ForConfig(a.api.Config())
	check(t, err)
	self := w.members[i]
	w.net.route(net.JoinHostPort(self.Addresses[0], "8443"), a.listener)
	dir := t.TempDir()
	project(t, dir, w.ca, self.Node, w.ca.Trust())
	a.Mesh, err = New(Config{
		Node: self.Node, Namespace: "test", Client: client, StateDir: t.TempDir(), TLSDir: dir,
		Listen: func(context.Context, string, string) (net.Listener, error) { return a.listener, nil },
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address == "[2001:db8::2]:8443" {
				select {
				case a.attempt6 <- struct{}{}:
				default:
				}
			}
			return w.net.dial(ctx, network, address)
		}, Observer: a.observations,
		Hello:     func(context.Context, string) []byte { return []byte("hello " + self.Node) },
		Connected: func(ctx context.Context, node string, hello []byte) { a.events <- node + " " + string(hello) },
		Message:   func(ctx context.Context, node string, body []byte) { a.events <- node + " " + string(body) },
		Accepted:  func(context.Context, string) {},
		Lost:      func(ctx context.Context, node string) { a.events <- node + " lost" },
	})
	check(t, err)
	// A real inotify read would prevent the bubble's clock from advancing.
	a.watchFiles = func(ctx context.Context, dir string, load func()) error {
		load()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-a.files:
				load()
			}
		}
	}
	return a
}

func (a *agent) start(t testing.TB) {
	a.run(t)
	synctest.Wait()
}

func (a *agent) run(t testing.TB) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	a.stop = sync.OnceFunc(func() { cancel(); check(t, receive(t, done)) })
	t.Cleanup(a.stop)
}

func (w *world) pair() (*agent, *agent) {
	a, b := w.agent(0), w.agent(1)
	a.start(w.t)
	b.start(w.t)
	equal(w.t, receive(w.t, a.events), "n1 hello n1")
	equal(w.t, receive(w.t, b.events), "n0 hello n0")
	synctest.Wait()
	return a, b
}

// Each direction must work independently, including the reverse of the
// connection that just carried the previous message.
func (w *world) mesh() []*agent {
	var nodes []*agent
	for i := range w.members {
		a := w.agent(i)
		nodes = append(nodes, a)
		a.start(w.t)
	}
	for _, a := range nodes {
		seen := map[string]bool{}
		for range len(nodes) - 1 {
			seen[receive(w.t, a.events)] = true
		}
		for _, m := range w.members {
			equal(w.t, seen[m.Node+" hello "+m.Node], m.Node != a.cfg.Node)
		}
	}
	synctest.Wait()
	return nodes
}

func TestFiveNodes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 5)
		nodes := w.mesh()
		for i, from := range nodes {
			equal(t, from.Members(), w.members)
			for offset := 1; offset < len(nodes); offset++ {
				to := nodes[(i+offset)%len(nodes)]
				equal(t, from.Send(to.cfg.Node, Message{Body: []byte("one")}), true)
				equal(t, from.Send(to.cfg.Node, Message{Body: []byte("two")}), true)
				equal(t, receive(t, to.events), from.cfg.Node+" one")
				equal(t, receive(t, to.events), from.cfg.Node+" two")
			}
		}
	})
}

func TestPartition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a, b := w.pair()
		w.net.route("192.0.2.2:8443", nil)
		equal(t, receive(t, a.events), "n1 lost")
		synctest.Wait()
		w.net.route("192.0.2.2:8443", b.listener)
		equal(t, receive(t, b.events), "n0 hello n0")
		synctest.Wait()
		equal(t, a.Send("n1", Message{Body: []byte("after")}), true)
		equal(t, receive(t, b.events), "n0 after")
		equal(t, len(a.events), 0)
	})
}

// synctest fails if any accept, watch, timer, reader or writer outlives
// the bubble. Explicitly join both Runs before test cleanup as well.
func TestShutdownJoinsWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := newWorld(t, 2).pair()
		a.stop()
		b.stop()
		synctest.Wait()
		equal(t, a.Send("n1", Message{}), false)
	})
}
