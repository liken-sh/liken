// The agent runs the copies of one node. Each copy has one goroutine that
// owns its replica.Copy and its store, and everything else reaches it as an
// event. So no copy waits for another one, and no peer holds up a copy.
//
// plans/00-design.md describes the parts, and plans/completed/05-the-node-agent.md
// the contracts between them.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/sqlite-operator/peers"
	"github.com/liken-sh/liken/sqlite-operator/store"
	"github.com/liken-sh/liken/sqlite-operator/watchdir"
)

const (
	// agentComponent is the name in the Events and the metrics.
	agentComponent = "sqlite-operator-node"
	runDir         = "/run/sqlite-operator"
	tlsDir         = "/run/peer-tls"
	// agentAddress has the answer to the probe.
	agentAddress = ":9203"
)

// agentConfig is one agent.
type agentConfig struct {
	Node, Namespace, Pod string
	// StateDir is on a disk. RunDir is in memory, and outlives the pod but
	// not the boot. TLSDir has the projected credentials.
	StateDir, RunDir, TLSDir string
	BootID                   string
	Client                   *apiclient.Client
	Watcher                  dynamic.Interface
	// Reserve is how many bytes of the disk the agent keeps for a full disk.
	Reserve int64
	// Free gives the free bytes of the disk with a directory.
	Free func(string) (int64, error)
	// ListenPeers and DialPeer default to TCP.
	ListenPeers func(context.Context, string, string) (net.Listener, error)
	DialPeer    func(context.Context, string, string) (net.Conn, error)
	// CheckLog is how many pages the log of a copy can have while a check of
	// its indexes reads.
	CheckLog int
	// Metrics serves the metrics. Nil serves none.
	Metrics net.Listener
	// Probes answers the probe of the kubelet. It is not the port of the
	// metrics, which a person can turn off. Nil answers none.
	Probes net.Listener
	Pace   agentPace
	// step lets a test end the agent between two steps of a repair.
	step func(context.Context, string) error
	// checking lets a test hold a check of the indexes that has begun.
	checking func(context.Context)
	// started gives a test the agent.
	started func(*nodeAgent)
}

// agentPace has the times between the works that nobody waits for. The zero value
// of a field selects its default.
type agentPace struct {
	// Collect is how long the rows of peers are collected for one merge.
	Collect time.Duration
	// Compare is the period of the backstop comparisons. See live.backstop.
	Compare time.Duration
	// ScrubEach is the pause between two batches of a scrub, and ScrubAgain
	// the one after a whole pass.
	ScrubEach, ScrubAgain time.Duration
	// CheckIndexes is the time between two checks of one table.
	CheckIndexes time.Duration
	// CheckAgain is the pause after a check that did not reach its end.
	CheckAgain time.Duration
	// Reread is the first pause before a damaged file is read again. It doubles with
	// each read that fails, up to 24 times as long.
	Reread time.Duration
	// KeepDamaged is how long the agent tries to read a damaged file whole before it
	// goes on without the blocks that the disk does not give. The programs wait
	// meanwhile.
	KeepDamaged time.Duration
	// Mount is how long a pod waits for a copy to open. The kubelet ends the
	// call after 2 minutes, and nobody would see why it took so long.
	Mount time.Duration
	// Asked is longer than the kubelet waits for a mount. The record of a mount
	// comes after the answer of the agent, so for this long a copy that was asked
	// for counts as mounted.
	Asked time.Duration
	// Again is the pause before the agent looks again whether a pod still has the
	// copy of a Database that is gone. The end of a mount without a record, and of
	// Asked, brings no event.
	Again time.Duration
	// Decide is how long a copy whose DatabaseCopy was deleted can take to compare
	// with the others, before it gets a new one.
	Decide time.Duration
	// Memory is the least pause after SQLite ran out of memory.
	Memory time.Duration
	// Status is the least time between two writes of one DatabaseCopy.
	Status time.Duration
	// Evictable hides the moments between an edit and its confirmation, so that
	// the condition SafeToEvict of a busy copy does not go back and forth.
	Evictable time.Duration
	// Drain is how long a stop waits for the unsent edits.
	Drain time.Duration
	// Rest is how long a copy is quiet before it gives back the memory of its
	// comparisons.
	Rest time.Duration
	// Close is how long nobody uses a store before its connections close. It is
	// short, because each comparison with a peer uses the store once, and a node can
	// have many quiet copies. To open them again takes about a millisecond.
	Close time.Duration
	// Late is how long a request to catch up can wait before the DatabaseCopy
	// and the log name the nodes that it waits for.
	Late time.Duration
	// Fresh is how long the first comparison can take and make the copy ready. On a slow
	// node it can take half an hour while others write.
	Fresh time.Duration
	// LeftOut is the pause after a comparison that left out a row.
	LeftOut time.Duration
}

func (p agentPace) orDefaults() agentPace {
	set := func(d *time.Duration, value time.Duration) {
		if *d == 0 {
			*d = value
		}
	}
	set(&p.Collect, time.Second)
	set(&p.Compare, 5*time.Minute)
	set(&p.ScrubEach, time.Second)
	set(&p.ScrubAgain, 24*time.Hour)
	set(&p.CheckIndexes, 24*time.Hour)
	set(&p.CheckAgain, time.Minute)
	set(&p.Reread, time.Hour)
	set(&p.KeepDamaged, 10*time.Minute)
	set(&p.Mount, 90*time.Second)
	set(&p.Asked, 5*time.Minute)
	set(&p.Again, time.Minute)
	set(&p.Decide, time.Minute)
	set(&p.Memory, 10*time.Second)
	set(&p.Status, 10*time.Second)
	set(&p.Evictable, 10*time.Second)
	set(&p.Drain, 5*time.Second)
	set(&p.Rest, 30*time.Second)
	set(&p.Close, 5*time.Second)
	set(&p.Late, 10*time.Second)
	set(&p.Fresh, time.Minute)
	set(&p.LeftOut, 10*time.Second)
	return p
}

// defaultReserve is enough for the log of a merge and for a program to delete
// rows.
const defaultReserve = 64 << 20

// nodeAgent has what the copies of the node share. No method waits for a disk, a
// socket, or a copy while it holds the lock.
type nodeAgent struct {
	cfg      agentConfig
	state    state
	mesh     *peers.Mesh
	metrics  *metrics
	recorder *events.Recorder
	space    *space
	cluster  *cluster
	retired  chan struct{}
	ends     context.Context // of the copies, after that of the agent

	mu        sync.Mutex
	databases map[uid]*database
	others    map[string]*otherAgent
	followed  map[string]*followed // the nodes that are away, and count
	mounted   map[uid]bool
	pods      map[uid][]podRef // the pods of the mounted copies
	sources   map[fileID]bool  // the directories that are mounted
	unread    string           // a record of a mount that the agent could not read
	readAgain *time.Timer
	removing  map[uid]bool  // the copies whose files are on their way to kept/
	checking  chan struct{} // has room for the one check of the indexes
	revision  uint64
	said      []byte // the last greeting, without its revision
	links     uint64
	turns     atomic.Int64 // of all copies, so a test sees one that never rests
	stopping  bool
	linked    bool          // whether linking is closed
	linking   chan struct{} // closed when the links can start
	running   sync.WaitGroup
}

// runAgent serves until ctx ends, and returns when every copy is closed.
func runAgent(ctx context.Context, cfg agentConfig) error {
	cfg.Pace = cfg.Pace.orDefaults()
	if cfg.CheckLog == 0 {
		cfg.CheckLog = defaultCheckLog
	}
	if cfg.checking == nil {
		cfg.checking = func(context.Context) {}
	}
	if cfg.Free == nil {
		cfg.Free = store.Free
	}
	if cfg.step == nil {
		cfg.step = func(context.Context, string) error { return nil }
	}
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return err
	}
	release, err := lockState(ctx, cfg.StateDir, "agent")
	if err != nil {
		return err
	}
	defer release()
	a := &nodeAgent{
		cfg: cfg, state: state(cfg.StateDir), metrics: newMetrics(), retired: make(chan struct{}, 1), linking: make(chan struct{}), checking: make(chan struct{}, 1),
		databases: map[uid]*database{}, others: map[string]*otherAgent{}, followed: map[string]*followed{}, mounted: map[uid]bool{}, removing: map[uid]bool{},
	}
	if cfg.started != nil {
		cfg.started(a)
	}
	return a.run(ctx)
}

func (a *nodeAgent) run(ctx context.Context) (err error) {
	if err := a.state.prepare(); err != nil {
		return fmt.Errorf("preparing the state directory: %w", err)
	}
	a.space = &space{dir: a.cfg.StateDir, free: a.cfg.Free, changed: a.reportAll,
		reserve: store.Reserve{Path: filepath.Join(a.cfg.StateDir, "reserve"), Size: a.cfg.Reserve}}
	a.metrics.space = a.space
	a.metrics.agent = a
	a.mesh, err = peers.New(peers.Config{
		Node: a.cfg.Node, Namespace: a.cfg.Namespace, Client: a.cfg.Watcher,
		StateDir: a.cfg.StateDir, TLSDir: a.cfg.TLSDir, Listen: a.cfg.ListenPeers, Dial: a.cfg.DialPeer,
		Observer: a.metrics, Hello: a.hello, Connected: a.connected, Message: a.message, Accepted: a.accepted, Lost: a.lostLink, Members: a.membersChanged,
	})
	if err != nil {
		return err
	}
	removed, left, err := a.state.finishRemovals()
	if err != nil {
		return fmt.Errorf("finishing the removal of a copy: %w", err)
	}
	for _, u := range removed {
		a.forgetCounter(u)
	}
	saved, err := a.state.load()
	if err != nil {
		return fmt.Errorf("reading the copies of this node: %w", err)
	}
	saved = slices.DeleteFunc(saved, func(f facts) bool { return slices.Contains(left, f.UID) })
	socket, err := a.listenMounts()
	if err != nil {
		return err
	}
	a.space.keep()

	// The copies stop first, while the links and the API client still work.
	ends, end := context.WithCancel(context.WithoutCancel(ctx))
	defer end()
	a.recorder = events.New(ends, a.cfg.Client, agentComponent, events.Options{Instance: a.cfg.Pod})
	var shared sync.WaitGroup
	failed := make(chan error, 8)
	start := func(what string, f func(context.Context) error) {
		shared.Go(func() {
			if err := f(ends); err != nil && ends.Err() == nil {
				failed <- fmt.Errorf("%s: %w", what, err)
			}
		})
	}
	a.ends = ends
	// A copy whose Database is gone must not go away before this.
	a.readMounts()
	a.cluster = a.watchCluster(ends)
	a.mu.Lock()
	for _, f := range saved {
		a.start(f)
	}
	if a.knowsItsCopies(saved) {
		a.link()
	}
	a.mu.Unlock()
	start("watching the mounts", func(ctx context.Context) error {
		return watchdir.Run(ctx, a.state.mounts(), a.readMounts)
	})
	// A person who deletes a damaged file sees the conditions change.
	start("watching the kept files", func(ctx context.Context) error {
		return watchdir.Run(ctx, a.state.kept(), a.reportAll)
	})
	start("watching the cluster", a.cluster.run)
	start("linking the peers", func(ctx context.Context) error {
		select {
		case <-a.linking:
			return a.mesh.Run(ctx)
		case <-ctx.Done():
			return nil
		}
	})
	start("looking at the disk", func(ctx context.Context) error { a.space.run(ctx); return nil })
	start("removing old copies", a.removeRetired)
	start("serving the mounts", func(ctx context.Context) error { return a.serveMounts(ctx, socket) })
	if a.cfg.Metrics != nil {
		start("serving the metrics", func(ctx context.Context) error {
			return serveMetrics(ctx, a.cfg.Metrics, a.metrics.registry)
		})
	}
	if a.cfg.Probes != nil {
		start("answering the probes", func(ctx context.Context) error {
			return serveHTTP(ctx, a.cfg.Probes, readiness(a.ready))
		})
	}

	select {
	case <-ctx.Done():
	case err = <-failed:
		slog.Error("Stopping the agent", "error", err)
		a.saysWhy(err)
	}
	socket.Close()
	a.stopCopies()
	flush, cancel := context.WithTimeout(ends, events.ShutdownTimeout)
	defer cancel()
	if err := a.recorder.Shutdown(flush); err != nil {
		slog.Warn("Could not post the last Events", "error", err)
	}
	end()
	// A reflector in its last backoff can take a minute. Nothing that it
	// does then matters.
	stopped := make(chan struct{})
	go func() { shared.Wait(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
	}
	return err
}

// saysWhy posts the error that ends the agent on each of its copies. The kubelet starts
// the agent again, and people look for the reason in the log of that one.
func (a *nodeAgent) saysWhy(err error) {
	a.mu.Lock()
	copies := slices.Collect(maps.Values(a.databases))
	a.mu.Unlock()
	for _, d := range copies {
		d.warn("AgentStopped", "The agent of the node stopped, and the kubelet starts it again. Until then the copy gets no edits of other nodes. The error: "+firstLetters(err.Error(), 500))
	}
}

// stopCopies ends every copy at the same time. Each one sends what is unsent
// for a bounded time.
func (a *nodeAgent) stopCopies() {
	a.mu.Lock()
	a.stopping = true
	for _, d := range a.databases {
		d.stop()
	}
	a.mu.Unlock()
	a.running.Wait()
}

// start makes the copy known to this agent and runs it. The caller has the
// lock.
func (a *nodeAgent) start(f facts) *database {
	d := newDatabase(a.ends, a, f)
	a.databases[f.UID] = d
	for name, n := range a.others {
		if h, has := n.holds[f.UID]; has {
			d.facts.Peers[name] = h.Durable
		}
	}
	d.name()
	a.tell(d)
	a.running.Go(func() { d.run() })
	return d
}

// removeRetired waits for the end of the 30 days of the oldest copy. The
// monotonic clock of Go does not see that somebody set the clock.
func (a *nodeAgent) removeRetired(ctx context.Context) error {
	last := time.Now()
	for {
		now := time.Now()
		left, err := a.state.clean(now.Sub(last), a.hasMounted)
		last = now
		if err != nil {
			slog.Error("Removing old copies", "error", err)
		}
		var due <-chan time.Time
		if left > 0 {
			// Nothing announces that time passed. Each run saves it, so a new
			// agent loses at most an hour.
			due = time.After(min(left, time.Hour))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-a.retired:
		case <-due:
		}
	}
}

func nudge(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

var errStopping = errors.New("the agent is stopping")
