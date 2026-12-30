package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// within bounds every wait of these tests. Real SQLite files need the
// kernel's inotify, which keeps the clock of a synctest bubble from moving,
// so the agents run in real time. An agent waits as long as lastRetry before it
// opens a copy again, and the work after that takes longer on a busy machine.
const within = 4 * lastRetry

// eventually looks again until the condition holds. The programs, the disk,
// and the kernel are outside the test, so nothing tells it when to look.
//
// An agent that ended by itself ends the wait too, because nothing would come any more.
func eventually(t testing.TB, what string, holds func() bool) {
	t.Helper()
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if holds() {
			return
		}
		if why := endedAgent(t.Name()); why != "" {
			t.Fatalf("%s. The test waited for this: %s", why, what)
		}
	}
	t.Fatalf("waited %s for this: %s", within, what)
}

// endedAgents says of a test which of its agents ended with an error, by its name.
var endedAgents sync.Map

// endedAgent also looks at the tests above this one, because a world can have subtests.
func endedAgent(test string) string {
	for {
		if why, ended := endedAgents.Load(test); ended {
			return why.(string)
		}
		above := strings.LastIndex(test, "/")
		if above < 0 {
			return ""
		}
		test = test[:above]
	}
}

// network joins the agents with pipes, which a test can cut.
type network struct {
	mu        sync.Mutex
	listeners map[string]*pipes // by address
	conns     []pipe
	cut       map[[2]string]bool
	stalled   map[string]chan struct{} // the nodes that read nothing
	silent    map[string]chan struct{} // the nodes whose power is cut, until the channel closes
}

// powerCut takes nodes off the network, and nobody hears of it: no message and no end of
// a link arrives. back gives them back, with everything that was on its way.
func (n *network) powerCut(nodes ...string) (back func()) {
	until := make(chan struct{})
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, node := range nodes {
		n.silent[node] = until
	}
	return sync.OnceFunc(func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		for _, node := range nodes {
			delete(n.silent, node)
		}
		close(until)
	})
}

// power blocks while one of two nodes has none.
func (n *network) power(a, b string) {
	for {
		n.mu.Lock()
		until := n.silent[a]
		if until == nil {
			until = n.silent[b]
		}
		n.mu.Unlock()
		if until == nil {
			return
		}
		<-until
	}
}

type pipe struct {
	from, to string
	conn     net.Conn
}

type pipes struct {
	node   string
	accept chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (p *pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.accept:
		return c, nil
	case <-p.closed:
		return nil, net.ErrClosed
	}
}
func (p *pipes) Addr() net.Addr { return &net.TCPAddr{} }
func (p *pipes) Close() error   { p.once.Do(func() { close(p.closed) }); return nil }

func (n *network) listen(node, address string) *pipes {
	p := &pipes{node: node, accept: make(chan net.Conn), closed: make(chan struct{})}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.listeners[address] = p
	return p
}

func (n *network) dial(ctx context.Context, from, address string) (net.Conn, error) {
	n.mu.Lock()
	to := n.listeners[address]
	if to == nil || n.cut[[2]string{from, to.node}] {
		n.mu.Unlock()
		return nil, syscall.ECONNREFUSED
	}
	a, b := net.Pipe()
	n.conns = append(n.conns, pipe{from, to.node, a})
	stall := n.stalled[to.node]
	n.mu.Unlock()
	select {
	case to.accept <- &reader{Conn: b, stall: stall, power: func() { n.power(from, to.node) }}:
		return a, nil
	case <-to.closed:
	case <-ctx.Done():
	}
	a.Close()
	return nil, syscall.ECONNREFUSED
}

// reader stops reading while its node is stalled.
type reader struct {
	net.Conn
	stall chan struct{}
	power func()
	bytes int
}

func (r *reader) Read(b []byte) (int, error) {
	// The handshake and the greeting pass, so that the link is up.
	if r.stall != nil && r.bytes > 16<<10 {
		<-r.stall
	}
	n, err := r.Conn.Read(b)
	r.power()
	r.bytes += n
	return n, err
}

// stall makes a node stop reading after the start of each link, until the
// channel closes.
func (n *network) stall(node string, until chan struct{}) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stalled[node] = until
}

// split cuts every link between two groups of nodes.
func (n *network) split(a, b []string, cut bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, x := range a {
		for _, y := range b {
			n.cut[[2]string{x, y}], n.cut[[2]string{y, x}] = cut, cut
		}
	}
	n.conns = slices.DeleteFunc(n.conns, func(p pipe) bool {
		if n.cut[[2]string{p.from, p.to}] {
			p.conn.Close()
			return true
		}
		return false
	})
}

// world is a cluster of whole agents in one process.
type world struct {
	t     testing.TB // of the case that runs now
	root  *testing.T
	api   *controlPlane
	ca    *podcertificatestest.CA
	net   *network
	pace  agentPace
	nodes map[string]*machine
}

// machine is one node. Its directories outlive its agent.
type machine struct {
	w       *world
	api     *controlPlane // the one of the world, unless a test sets another
	name    string
	address string
	dir     string
	boot    string
	stop    func()
	*program
	agent    atomic.Pointer[nodeAgent]
	crash    string // the step of a repair at which the agent dies
	died     atomic.Bool
	reading  chan struct{} // the read of a damaged file waits for its end
	noMemory atomic.Bool   // the next repair runs out of memory
	disk     *badDisk      // when set, it hears of each step
	// others do something during a repair. committed is whether a program got its edit
	// into the file then.
	others    sync.WaitGroup
	beside    func(step string) // see besideAnother
	committed atomic.Bool
	free      func(string) (int64, error)
	reserve   int64       // 1 MiB when it is zero
	mayEnd    bool        // the agent can end with an error
	ended     atomic.Bool // it did
	// With held, a check of the indexes says so and reads until it is stopped.
	held     chan struct{}
	checkLog int
}

// quick has no second comparison and no second scrub within a test. They
// would hide an event that is missing.
var quick = agentPace{Collect: 50 * time.Millisecond, Compare: time.Hour, ScrubEach: 50 * time.Millisecond,
	ScrubAgain: time.Hour, Status: 20 * time.Millisecond, Drain: 2 * time.Second, Rest: 50 * time.Millisecond, Close: 20 * time.Millisecond, Late: 200 * time.Millisecond, KeepDamaged: 300 * time.Millisecond, CheckIndexes: time.Hour, CheckAgain: 20 * time.Millisecond, Evictable: 200 * time.Millisecond,
	Asked: 300 * time.Millisecond, Again: 100 * time.Millisecond, Decide: 300 * time.Millisecond, LeftOut: 200 * time.Millisecond}

// scenario is one case in a cluster that others used before it. It leaves
// every node running, linked, and whole.
type scenario struct {
	name string
	run  func(t *testing.T, w *world)
}

// play runs the cases in their order, and ends at the first that fails.
func (w *world) play(scenarios []scenario) {
	for _, s := range scenarios {
		if !w.root.Run(s.name, func(t *testing.T) {
			w.t = t
			defer func() { w.t = w.root }()
			s.run(t, w)
		}) {
			return
		}
	}
}

// newWorld has the given nodes. A name that ends in "-keeper" is one whose
// copies are durable.
func newWorld(t *testing.T, names ...string) *world {
	w := &world{t: t, root: t, api: newControlPlane(t), ca: podcertificatestest.NewCA(t, podcertificates.ECDSAP384), pace: quick,
		net:   &network{listeners: map[string]*pipes{}, cut: map[[2]string]bool{}, stalled: map[string]chan struct{}{}, silent: map[string]chan struct{}{}},
		nodes: map[string]*machine{}}
	t.Cleanup(func() { endedAgents.Delete(t.Name()) })
	w.api.put("databases", aDatabase(firstSchema))
	for _, name := range names {
		w.add(name)
	}
	return w
}

func (w *world) add(name string) *machine {
	dir := shortDir(w.root)
	m := &machine{w: w, api: w.api, name: name, address: fmt.Sprintf("192.0.2.%d", len(w.nodes)+1), dir: dir, boot: "boot-1"}
	check(w.t, os.MkdirAll(m.path("tls"), 0o700))
	leaf := podcertificates.ServiceAccountLeaf("sqlite.liken.sh", "test", agentComponent, name+".sqlite-peer")
	check(w.t, os.WriteFile(m.path("tls/credentials.pem"), w.ca.Credentials(w.t, leaf), 0o600))
	check(w.t, os.WriteFile(m.path("tls/ca.pem"), w.ca.Trust(), 0o600))
	w.nodes[name] = m
	w.api.put("nodes", aNode(name, strings.HasSuffix(name, "-keeper")))
	w.api.put("endpointslices", w.slice())
	return m
}

func (w *world) slice() map[string]any {
	var endpoints []any
	for _, name := range slices.Sorted(maps.Keys(w.nodes)) {
		m := w.nodes[name]
		endpoints = append(endpoints, map[string]any{"nodeName": name, "addresses": []string{m.address},
			"targetRef": map[string]string{"kind": "Pod", "uid": "pod-" + name}, "conditions": map[string]bool{"ready": true}})
	}
	return map[string]any{"apiVersion": "discovery.k8s.io/v1", "kind": "EndpointSlice", "addressType": "IPv4",
		"metadata": map[string]any{"name": "peers", "namespace": "test"}, "endpoints": endpoints}
}

func (m *machine) path(name string) string { return filepath.Join(m.dir, name) }
func (m *machine) metricsAddress() string  { return net.JoinHostPort(m.address, "9200") }
func (m *machine) probesAddress() string   { return net.JoinHostPort(m.address, "9203") }
func (m *machine) copyDir() string         { return m.path("state/copies/" + databaseUID) }

// start runs the agent of the node until stop or the end of the test.
func (m *machine) start() *machine {
	t := m.w.t
	watcher, err := informer.ForConfig(m.api.Config())
	check(t, err)
	listener := m.w.net.listen(m.name, net.JoinHostPort(m.address, "8443"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	m.ended.Store(false)
	m.agent.Store(nil)
	exists := make(chan struct{})
	up := sync.OnceFunc(func() { close(exists) })
	go func() {
		defer up()
		err := runAgent(ctx, agentConfig{
			Node: m.name, Namespace: "test", Pod: "pod-" + m.name, StateDir: m.path("state"), RunDir: m.path("run"), TLSDir: m.path("tls"),
			started: func(a *nodeAgent) { m.agent.Store(a); up() }, Metrics: m.w.net.listen(m.name, m.metricsAddress()), Probes: m.w.net.listen(m.name, m.probesAddress()),
			CheckLog: m.checkLog,
			checking: func(ctx context.Context) {
				if m.held != nil {
					select {
					case m.held <- struct{}{}:
						<-ctx.Done()
					case <-ctx.Done():
					}
				}
			},
			Free: m.free,
			step: func(ctx context.Context, name string) error {
				if m.disk != nil {
					m.disk.reaches(name)
				}
				if m.beside != nil {
					m.beside(name)
				}
				if name == "reading" && m.reading != nil {
					select {
					case <-m.reading:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				if m.noMemory.CompareAndSwap(true, false) {
					return store.ErrMemory
				}
				if name != m.crash {
					return nil
				}
				m.died.Store(true)
				cancel()
				return errors.New("the agent dies here")
			},
			BootID: m.boot, Client: apiclient.New(apiservertest.Host, m.api.Client(), ""), Watcher: watcher, Reserve: cmp.Or(m.reserve, 1<<20), Pace: m.w.pace,
			ListenPeers: func(context.Context, string, string) (net.Listener, error) { return listener, nil },
			DialPeer: func(ctx context.Context, _, address string) (net.Conn, error) {
				return m.w.net.dial(ctx, m.name, address)
			},
		})
		if err != nil && !m.mayEnd {
			endedAgents.Store(m.w.root.Name(), fmt.Sprintf("the agent of %s ended with %v", m.name, err))
		}
		m.ended.Store(true) // before done, or it could come after the start of the next agent
		done <- err
	}()
	m.stop = sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			switch {
			case err != nil && !m.mayEnd:
				m.w.root.Errorf("the agent of %s ended with %v", m.name, err)
			case err != nil && m.w.root.Failed():
				m.w.root.Logf("the agent of %s ended with %v", m.name, err)
			}
		case <-time.After(within):
			m.w.root.Errorf("the agent of %s did not stop", m.name)
		}
	})
	m.w.root.Cleanup(m.stop)
	<-exists // or its start failed
	return m
}

// plugin calls the agent as the CSI plugin does.
func (m *machine) plugin() *mounts.Client { return mounts.NewClientAt(m.path("run/mounts.sock")) }

// agentReady asks as the probe of the pod does.
func (m *machine) agentReady() error {
	status, body, err := m.get(m.probesAddress(), "/ready")
	if err == nil && status != http.StatusOK {
		err = errors.New(body)
	}
	return err
}

func (m *machine) mount(wait int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	_, err := m.plugin().Mount(ctx, mounts.MountRequest{Namespace: "test", Database: "progress", PodUID: "pod", WaitForDataSeconds: wait})
	return err
}

// use mounts the copy and opens it as a program.
func (m *machine) use() *machine {
	m.w.t.Helper()
	eventually(m.w.t, "the copy of "+m.name+" mounts", func() bool { return m.mount(0) == nil })
	if m.program != nil {
		m.program.kill()
	}
	m.program = m.open()
	return m
}

// socket is a connection to notify.sock.
type socket struct {
	t    testing.TB
	conn net.Conn
	in   *bufio.Reader
}

type notice struct {
	ID          string
	Changed     *int64
	Site        string
	Durable     *int64
	Overwritten []overwritten
	Ready       *bool
	CaughtUp    *bool
	Reason      string
	Message     string
	Error       refusalNotice
}

type refusalNotice struct{ Reason, Message string }

func (m *machine) notify() *socket {
	m.w.t.Helper()
	var conn net.Conn
	eventually(m.w.t, "notify.sock of "+m.name+" answers", func() (ok bool) {
		c, err := net.Dial("unix", filepath.Join(m.copyDir(), notifySocket))
		conn = c
		return err == nil
	})
	m.w.t.Cleanup(func() { conn.Close() })
	return &socket{m.w.t, conn, bufio.NewReader(conn)}
}

func (s *socket) send(line string) {
	s.t.Helper()
	_, err := s.conn.Write([]byte(line + "\n"))
	check(s.t, err)
}

// next gives the next line that is not about a change.
func (s *socket) next(limit time.Duration) (notice, error) {
	s.conn.SetReadDeadline(time.Now().Add(limit))
	for {
		line, err := s.in.ReadBytes('\n')
		if err != nil {
			return notice{}, err
		}
		var n notice
		if err := json.Unmarshal(line, &n); err != nil {
			return n, err
		}
		if n.Changed == nil {
			return n, nil
		}
	}
}

func (s *socket) answer() notice {
	s.t.Helper()
	n, err := s.next(within)
	check(s.t, err)
	return n
}

func (s *socket) wait(e edits) {
	s.send(fmt.Sprintf(`{"wait":{"site":"%s","from":%d,"through":%d}}`, strconv.FormatInt(e.Site, 10), e.From, e.Through))
}

func (s *socket) durable(e edits) notice {
	s.t.Helper()
	s.wait(e)
	return s.isDurable()
}

func (s *socket) isDurable() notice {
	s.t.Helper()
	n := s.answer()
	if n.Durable == nil {
		s.t.Fatalf("the wait ended with %+v", n)
	}
	return n
}

func TestMain(m *testing.M) {
	if path := os.Getenv(programFile); path != "" {
		serveProgram(path)
		return
	}
	debug.SetGCPercent(400)         // Each SQLite connection has much memory, and no pointers.
	debug.SetMemoryLimit(400 << 20) // The race detector needs five times as much.
	if os.Getenv("AGENT_LOG") == "" {
		slog.SetDefault(slog.New(slog.DiscardHandler))
	}
	watchDisks()
	os.Exit(m.Run())
}
