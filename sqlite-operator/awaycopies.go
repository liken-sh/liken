package main

import (
	"context"
	"maps"
	"net/url"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// An agent that is away can have confirmed an edit, so a copy that catches up
// counts it. A machine that never had the Database confirmed nothing, and it
// can be off for weeks. The API server tells the two apart, because of a rule
// that every agent keeps:
//
//	The DatabaseCopy of a node exists before its agent confirms a row to
//	any peer, and before it greets a peer with the copy.
//
// So a list that began after a question has every node that confirmed an edit
// before the question. A person says that a machine is gone by deleting its
// Node or its DatabaseCopy.

// census is the last list of the nodes that have a DatabaseCopy of a
// Database. The lock of the agent guards it.
type census struct {
	at     time.Time // when the list began, or zero when it can be wrong
	last   time.Time // when the last one began, whatever came of it
	nodes  map[string]bool
	asking bool
	// failed is when the last list began that got no answer.
	failed time.Time
	// wake ends the pause of a list that failed, for a new question.
	wake   chan struct{}
	missed bool // something changed while the list was under way
}

// outdate makes the next question start another list.
func (c *census) outdate() { c.at, c.missed = time.Time{}, c.asking }

// censusEach is the least time between two lists for one Database, however
// often its programs ask.
const censusEach = time.Second

// askCensus lists the DatabaseCopies, unless a list began after the given
// time. The copy gets the result with its next facts.
func (d *database) askCensus(since time.Time) {
	d.agent.mu.Lock()
	defer d.agent.mu.Unlock()
	if d.census.at.After(since) || d.facts.Name == "" {
		return
	}
	if d.census.asking {
		if !d.census.failed.After(since) {
			nudge(d.census.wake)
		}
		return
	}
	d.census.asking, d.census.wake = true, make(chan struct{}, 1)
	go d.takeCensus(d.facts.Namespace, d.census.last.Add(censusEach), d.census.wake)
}

// takeCensus tries until the API server answers. Until then every node that
// is away counts. A new question does not wait for the end of a long pause.
func (d *database) takeCensus(namespace string, notBefore time.Time, wake <-chan struct{}) {
	pause := time.Until(notBefore)
	for retry := firstRetry; ; retry = min(2*retry, lastRetry) {
		select {
		case <-d.ctx.Done():
			return
		case <-time.After(pause):
		case <-wake:
			time.Sleep(min(pause, censusEach))
		}
		// A peer that greets this agent during the list can be too new for it.
		known, began := d.current().Peers, time.Now()
		nodes, err := d.listCopies(namespace)
		if err == nil {
			d.agent.counted(d, began, known, nodes)
			return
		}
		if d.ctx.Err() == nil {
			d.log.Warn("Could not list the DatabaseCopies", "after", retry, "error", err)
			d.agent.uncounted(d, began)
		}
		pause = retry
	}
}

// listCopies reads from the API server and not from a cache, which could lack
// a new DatabaseCopy.
func (d *database) listCopies(namespace string) (map[string]bool, error) {
	var list struct {
		Items []sqlite.DatabaseCopy `json:"items"`
	}
	// The names of the nodes are in the spec, so a list of the metadata alone
	// would not do.
	path := copiesPath(namespace) + "?fieldSelector=" + url.QueryEscape("spec.databaseUID="+d.uid.String())
	if err := d.agent.cfg.Client.WithContext(d.ctx).RequestJSON("GET", path, nil, &list); err != nil {
		return nil, err
	}
	nodes := map[string]bool{}
	for _, c := range list.Items {
		if c.IsFor(types.UID(d.uid.String()), c.Spec.Node) {
			nodes[c.Spec.Node] = true
		}
	}
	return nodes, nil
}

// uncounted takes the failure of a list. A question from before it goes on with
// the list of the peers.
func (a *nodeAgent) uncounted(d *database, began time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	d.census.failed, d.census.last = began, began
	a.tell(d)
}

// counted takes the result of a list. A peer that is away and was known
// before the list had a DatabaseCopy then, so somebody deleted it since.
func (a *nodeAgent) counted(d *database, began time.Time, known, nodes map[string]bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	last := began
	if d.census.missed {
		began = time.Time{}
	}
	d.census = census{at: began, last: last, nodes: nodes}
	for name := range known {
		if _, listed := d.facts.Peers[name]; listed && !nodes[name] && !a.speaks(name) {
			d.log.Info("Forgetting a node without a DatabaseCopy", "node", name)
			delete(d.facts.Peers, name)
		}
	}
	for name := range nodes {
		if name != a.cfg.Node && !a.speaks(name) {
			a.follow(name)
		}
	}
	a.tell(d)
}

// speaks reports whether the agent of a node is linked and said what it has.
// It needs the lock, as all below.
func (a *nodeAgent) speaks(name string) bool {
	n := a.others[name]
	return n != nil && n.up && n.told
}

// follow watches the DatabaseCopies of a node that is away, because nothing
// else reports that somebody deleted one.
func (a *nodeAgent) follow(name string) {
	if a.followed[name] != nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ends)
	changed := func() { a.followedChanged(name) }
	a.followed[name] = &followed{cancel, informer.Start(ctx, a.cfg.Watcher,
		informer.Source{Resource: databaseCopies, FieldSelector: "spec.node=" + name},
		informer.Options{
			Handler: cache.ResourceEventHandlerFuncs{DeleteFunc: func(any) { changed() }},
			Synced:  changed, Recovered: changed, UnreadyOnWatchError: true,
			Transform: func(o *unstructured.Unstructured) { delete(o.Object, "status") },
		})}
}

type followed struct {
	cancel context.CancelFunc
	copies *informer.Collection
}

var databaseCopies = schema.GroupVersionResource{Group: sqlite.Group, Version: "v1alpha1", Resource: "databasecopies"}

// unfollow runs when the node speaks for itself, or is gone.
func (a *nodeAgent) unfollow(name string) {
	if f := a.followed[name]; f != nil {
		f.cancel()
		delete(a.followed, name)
	}
}

// followedChanged makes the copies ask again when a DatabaseCopy that they
// count is gone.
func (a *nodeAgent) followedChanged(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.followed[name]
	if f == nil {
		return
	}
	v := f.copies.View()
	if !v.Ready() {
		return
	}
	for _, d := range a.databases {
		if !d.census.nodes[name] {
			continue
		}
		if a.copyOf(d, v, name) == nil {
			d.census.outdate()
			a.tell(d)
		}
	}
}

// strangers are the nodes that can have a copy and are not among the peers.
// A list that began after the question has all of them. Before that, each
// node of the peer list that does not speak counts too.
func (w *wants) strangers(since time.Time) []string {
	names := slices.Clone(w.holders)
	if !w.census.After(since) {
		names = append(names, w.silent...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// strange finds the strangers for a copy.
func (a *nodeAgent) strange(d *database, w *wants) {
	stranger := func(name string) bool {
		_, known := d.facts.Peers[name]
		return name != a.cfg.Node && !known && !a.speaks(name)
	}
	for _, m := range a.mesh.Members() {
		if stranger(m.Node) {
			w.silent = append(w.silent, m.Node)
		}
	}
	w.census, w.uncounted = d.census.at, d.census.failed
	w.holders = slices.DeleteFunc(slices.Collect(maps.Keys(d.census.nodes)), func(name string) bool { return !stranger(name) })
}
