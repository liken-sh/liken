package main

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"sync/atomic"
	"time"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// cluster is what the agent watches in the API server. While the API server
// is away, the views are not ready, and the copies go on with their facts.
type cluster struct {
	agent     *nodeAgent
	wake      chan struct{}
	databases informer.View
	nodes     informer.View
	copies    informer.Held
	stopped   []<-chan struct{}
	// read says that each watch has read its objects once. The copies go on
	// without the API server, so a later outage does not change it.
	read struct{ databases, nodes, copies atomic.Bool }
}

// waits names what the agent does not serve or see yet. The pod is ready when
// this is empty. A copy that is not open does not count: its DatabaseCopy says
// so, and it must not hold up the drain of a node for the other Databases.
func (a *nodeAgent) waits() (missing []string) {
	c := a.cluster
	for _, part := range []struct {
		name  string
		ready bool
	}{
		{"the Databases", c.read.databases.Load()},
		{"the Nodes", c.read.nodes.Load()},
		{"the DatabaseCopies", c.read.copies.Load()},
		{"the port and the list of the peers", a.mesh.Ready()},
	} {
		if !part.ready {
			missing = append(missing, part.name)
		}
	}
	return missing
}

func (a *nodeAgent) watchCluster(ctx context.Context) *cluster {
	c := &cluster{agent: a, wake: make(chan struct{}, 1)}
	changed := func() { nudge(c.wake) }
	watch := func(resource schema.GroupVersionResource, selector string, handler cache.ResourceEventHandler, options informer.Options) informer.View {
		options.Handler, options.Synced, options.Recovered, options.UnreadyOnWatchError = handler, changed, changed, true
		w := informer.Start(ctx, a.cfg.Watcher, informer.Source{Resource: resource, FieldSelector: selector}, options)
		c.stopped = append(c.stopped, w.Done())
		return w.View()
	}
	anything := cache.ResourceEventHandlerFuncs{
		AddFunc: func(any) { changed() }, DeleteFunc: func(any) { changed() }, UpdateFunc: func(any, any) { changed() },
	}
	group := func(resource string) schema.GroupVersionResource {
		return schema.GroupVersionResource{Group: sqlite.Group, Version: "v1alpha1", Resource: resource}
	}
	c.databases = watch(group("databases"), "", anything, informer.Options{})
	labelled := anything
	labelled.UpdateFunc = func(old, next any) {
		a, e1 := informer.Convert[core.Node](old)
		b, e2 := informer.Convert[core.Node](next)
		if e1 != nil || e2 != nil || a.UID != b.UID || !maps.Equal(a.Labels, b.Labels) {
			changed()
		}
	}
	c.nodes = watch(schema.GroupVersionResource{Version: "v1", Resource: "nodes"}, "", labelled, informer.Options{
		Transform: func(o *unstructured.Unstructured) { delete(o.Object, "status"); delete(o.Object, "spec") },
	})
	c.copies = informer.Held{Versions: memo.New(), View: watch(databaseCopies, "spec.node="+a.cfg.Node, anything, informer.Options{})}
	return c
}

func (c *cluster) run(ctx context.Context) error {
	var again <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			for _, done := range c.stopped {
				<-done
			}
			return nil
		case <-c.wake:
		case <-again:
		}
		again = nil
		if c.agent.reconcile() {
			again = time.After(c.agent.cfg.Pace.Again)
		}
	}
}

// reconcile brings the facts of every copy up to date. It reports whether a copy
// waits for its unmount.
func (a *nodeAgent) reconcile() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping {
		return false
	}
	if v := a.cluster.nodes; v.Ready() {
		a.cluster.read.nodes.Store(true)
		a.forgetNodes(v)
	}
	// An unready view proves nothing about an object that it lacks, and a
	// kind that the cluster does not serve now says nothing about its
	// objects.
	if v := a.cluster.databases; v.Ready() && !v.Absent {
		a.cluster.read.databases.Store(true)
		present := map[uid]*sqlite.Database{}
		for _, d := range informer.CachedList[sqlite.Database](v) {
			if u, err := parseUID(string(d.UID)); err == nil {
				present[u] = &d
			}
		}
		for u, d := range a.databases {
			if found := present[u]; found != nil {
				d.gone = false
				a.learn(d, found)
			} else if d.facts.Name != "" || len(present) > 0 {
				a.end(d)
			}
		}
	}
	if v := a.cluster.copies.View; v.Ready() && !v.Absent {
		a.register(v)
		a.cluster.read.copies.Store(true)
		a.link()
	}
	a.tellAll()
	a.announce()
	for _, d := range a.databases {
		nudge(d.publish)
	}
	return a.stranded()
}

// forgetNodes drops the peers whose Node is gone. A node that is only away
// could come back with edits.
func (a *nodeAgent) forgetNodes(v informer.View) {
	gone := func(name string) bool {
		_, exists, err := v.Store.GetByKey(name)
		n := a.others[name]
		return err == nil && !exists && (n == nil || !n.up)
	}
	for _, d := range a.databases {
		maps.DeleteFunc(d.facts.Peers, func(name string, _ bool) bool { return gone(name) })
	}
	maps.DeleteFunc(a.others, func(name string, _ *otherAgent) bool { return gone(name) })
	for name := range a.followed {
		if gone(name) {
			a.unfollow(name)
		}
	}
}

// register finds which copies have their DatabaseCopy. The watch shows a new
// one only after the API server has it.
func (a *nodeAgent) register(v informer.View) {
	for _, d := range a.databases {
		if d.facts.Name == "" || d.gone {
			continue
		}
		if exists := a.copyOf(d, v, a.cfg.Node) != nil; exists || !d.facts.Registered {
			d.facts.Registered = exists
			if exists {
				d.facts.Boot, d.deleted = a.cfg.BootID, time.Time{}
			}
			continue
		}
		a.objectDeleted(d)
	}
}

// learn takes the facts of a Database. Only the operator decides about a
// schema, so the one in the spec does not count.
func (a *nodeAgent) learn(d *database, from *sqlite.Database) {
	f := &d.facts
	f.Namespace, f.Name = from.Namespace, from.Name
	if from.Status.Schema != "" {
		f.Schema = from.Status.Schema
	}
	f.Copies = max(int(from.Spec.Durable.Copies), 0)
	if f.Copies == 0 {
		f.Copies = 2 // the default of the CRD
	}
	f.PageSize = cmp.Or(int(from.Spec.PageSize), store.DefaultPageSize)
	d.name()
	if durable, known := a.matches(from.Spec.Durable.NodeSelector); known {
		f.Durable = durable
	}
}

// matches reports whether this node can hold a durable copy.
func (a *nodeAgent) matches(selector *meta.LabelSelector) (durable, known bool) {
	if selector == nil {
		return true, true
	}
	self, ok := informer.Cached[core.Node](a.cluster.nodes, a.cfg.Node)
	if !ok {
		return false, false
	}
	s, err := meta.LabelSelectorAsSelector(selector)
	if err != nil {
		slog.Error("Reading durable.nodeSelector", "error", err)
		return false, false
	}
	return s.Matches(labels.Set(self.Labels)), true
}

// end retires the copy of a Database that is gone, unless a pod has it. It needs
// the lock.
func (a *nodeAgent) end(d *database) {
	if !a.claim(d) {
		a.strand(d)
		return
	}
	slog.Info("The Database is gone, so its copy goes away in 30 days", "database", d.facts.Namespace+"/"+d.facts.Name, "databaseUID", d.uid)
	delete(a.databases, d.uid)
	a.metrics.forget(d)
	a.removing[d.uid] = true // A mount finds the files only when they are moved.
	d.retire()
}
