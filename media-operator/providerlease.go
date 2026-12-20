package main

import (
	"context"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/informer"
	"k8s.io/client-go/dynamic"
)

var leaseResource = resourceOf("coordination.k8s.io/v1", "leases")

type providerLease struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     struct {
		HolderIdentity       string `json:"holderIdentity"`
		RenewTime            string `json:"renewTime"`
		LeaseDurationSeconds int32  `json:"leaseDurationSeconds"`
	} `json:"spec"`
}

// Players can share one provider. Keep one name-selected watch for each
// Lease that a bound provider reports. An unreadable Lease must never
// delay players in other rooms.
type providerLeases struct {
	ctx     context.Context
	client  dynamic.Interface
	wake    chan<- struct{}
	watches map[string]*leaseWatch
}

type leaseWatch struct {
	stop       context.CancelFunc
	collection *informer.Collection
	used       bool
	mutex      sync.Mutex
	current    providerTerm
	timer      *time.Timer
	closed     bool
}

type providerTerm struct {
	watch    *leaseWatch
	known    bool
	holder   string
	deadline time.Time
	term     int64
	uid      string
}

// A direct write to a fallback sink can run before the pass sees a
// change of holder. Check the watch again at the point of use.
func (term providerTerm) live(now time.Time) bool {
	w := term.watch
	if w == nil || !w.collection.Synced() {
		return false
	}
	w.mutex.Lock()
	defer w.mutex.Unlock()
	return !w.closed && term.term == w.current.term && now.Before(w.current.deadline)
}

func (w *leaseWatch) observe(lease *providerLease, wake chan<- struct{}) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	if w.closed {
		return
	}
	if w.timer != nil {
		w.timer.Stop()
	}
	before := w.current
	now := time.Now()
	next := providerTerm{watch: w, known: true, term: before.term}
	if lease != nil && !lease.Metadata.deleting() {
		next.uid = lease.Metadata.UID
		next.holder = lease.Spec.HolderIdentity
		renewed, _ := time.Parse(time.RFC3339Nano, lease.Spec.RenewTime)
		next.deadline = renewed.Add(time.Duration(lease.Spec.LeaseDurationSeconds) * time.Second)
		if next.deadline.After(now) {
			w.timer = time.AfterFunc(time.Until(next.deadline), func() { signalWake(wake) })
		}
	}
	// The pass can be busy during a change of holder or a lapse in
	// renewals. A later renewal cannot make the old report current again.
	if next.uid != before.uid || next.holder != before.holder || !now.Before(before.deadline) {
		next.term++
	}
	w.current = next
	signalWake(wake)
}

func (l *providerLeases) read(ref ProviderLeaseRef) providerTerm {
	key := namespacedKey(ref.Namespace, ref.Name)
	if l.watches == nil {
		l.watches = map[string]*leaseWatch{}
	}
	w := l.watches[key]
	if w == nil {
		ctx, cancel := context.WithCancel(l.ctx)
		w = &leaseWatch{stop: cancel}
		one := informer.One{Resource: leaseResource, Namespace: ref.Namespace, Name: ref.Name, What: "the provider Lease " + key}
		w.collection = informer.WatchOne(ctx, l.client, one, func(lease *providerLease) { w.observe(lease, l.wake) }, func() { signalWake(l.wake) })
		l.watches[key] = w
	}
	w.used = true
	if !w.collection.Synced() {
		return providerTerm{}
	}
	w.mutex.Lock()
	defer w.mutex.Unlock()
	return w.current
}

func (l *providerLeases) prune() {
	for key, w := range l.watches {
		if w.used {
			w.used = false
			continue
		}
		w.stop()
		w.mutex.Lock()
		w.closed = true
		if w.timer != nil {
			w.timer.Stop()
		}
		w.mutex.Unlock()
		delete(l.watches, key)
	}
}
