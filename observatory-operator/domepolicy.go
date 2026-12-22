package main

// The lock relay also keeps each running mount's DOME_POLICY in line
// with its observatory's domes. A mount under DOME_LOCKS keeps the last
// dome report it received, so when a person deletes the observatory's
// last dome, the mount stays locked to a parked dome that no longer
// exists. The relay's pass then writes DOME_IGNORED to each mount of
// that observatory, without waiting for the next Configure. A dome
// declared during a session counts only from the next session
// (tree.server), whose Configure writes DOME_LOCKS.
//
// The pass acts only on a telescope whose reservation is Ready, because
// Configure writes the policy during activation, and connections.go
// writes it again after a mount's driver restarts.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/liken-sh/liken/observatory-operator/indi"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// policyWait is the time limit for one write of a mount's DOME_POLICY
// and its configuration save.
const policyWait = 30 * time.Second

// mountPolicies is the state of the pass between runs.
type mountPolicies struct {
	group sync.WaitGroup
	mu    sync.Mutex
	// tried holds the last write to each mount.
	tried map[string]*policyWrite
	// seen is the version of the stores and the INDI epoch at the last
	// pass. An update of a property, such as a mount's position, changes
	// neither, so the pass returns at once for it.
	seen [2]uint64
}

// policyWrite is the last write of a policy to one mount.
type policyWrite struct {
	// key is the server's epoch and the policy. A driver that restarts
	// starts a new epoch, so it is written again.
	key string
	// writing is true during the write. The epoch can change during a
	// write, for example when the driver defines a property, and without
	// this the next pass would start a second write and a second save of
	// the driver's configuration file.
	writing bool
	// next is when to write again after the driver did not answer, and
	// wait is the wait before it. next is zero after a write that the
	// driver took, and after one that it refused with an Alert, because
	// it would refuse the same policy again.
	wait time.Duration
	next time.Time
}

// keepDomePolicies writes DOME_POLICY to each connected mount of a
// Ready reservation's telescope whose policy differs from what its
// observatory's domes require, and saves the driver's configuration
// (lockPolicy). Each write runs on its own goroutine, so a slow driver
// does not delay the lock relay.
//
// It returns when the next write is due, or the zero time. A write that
// timed out or lost its connection is due again after a wait that
// doubles from reconnectFirst to reconnectLimit. The driver sends
// nothing when it could take the write again, so only a timer can tell.
func (o *operator) keepDomePolicies(ctx context.Context, p *mountPolicies) time.Time {
	now := [2]uint64{o.stores.version.Load(), epochs.Load()}
	if due := p.due(); now == p.seen && (due.IsZero() || time.Now().Before(due)) {
		return due
	}
	p.seen = now
	// Take the snapshot after reading the versions, so a change that
	// arrives in between changes the versions again and starts another
	// pass.
	t := o.snapshot()
	needed := map[string]bool{}
	for _, site := range sortedNames(t.observatories) {
		locked := len(domesOf(t, t.observatories[site])) > 0
		want := "DOME_IGNORED"
		if locked {
			want = "DOME_LOCKS"
		}
		for _, telescope := range sortedNames(t.telescopes) {
			holder, held := o.claims.holderOf(telescope)
			if !held || t.telescopes[telescope].Spec.Observatory != site {
				continue
			}
			if res := t.reservations[holder]; res == nil || res.Status.Phase != observatory.ReservationReady {
				continue
			}
			ref := serverRef{observatory.TelescopeKind, telescope}
			for _, h := range o.handlesOf(t, ref, t.devicesOf(ref, observatory.MountKind)) {
				policy, ok := h.client().Property(h.name, "DOME_POLICY")
				if !ok || !h.connected() || isOn(policy, want) {
					continue
				}
				id, key := h.server.name+"/"+h.name, fmt.Sprintf("%d %s", h.server.epoch.Load(), want)
				needed[id] = true
				if !p.start(id, key) {
					continue
				}
				p.group.Go(func() {
					var err error
					defer func() {
						p.finish(id, err)
						o.changed.notify()
					}()
					wait, cancel := context.WithTimeout(ctx, policyWait)
					defer cancel()
					var notes []string
					if _, err = lockPolicy(wait, h, "DOME_POLICY", "DOME_LOCKS", "DOME_IGNORED", locked, &notes); err != nil {
						o.logf("writing %s to %s: %v", want, h, err)
					}
					for _, note := range notes {
						o.logf("writing %s to %s: %s", want, h, note)
					}
				})
			}
		}
	}
	p.forget(needed)
	return p.due()
}

// start marks a write to a mount as in progress. It returns false while
// another write is in progress, and when the same policy was written to
// the same driver before and is not due again.
func (p *mountPolicies) start(id, key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	last, ok := p.tried[id]
	switch {
	case !ok:
		last = &policyWrite{}
		p.tried[id] = last
	case last.writing:
		return false
	case last.key != key:
		last.wait = 0
	case last.next.IsZero() || time.Now().Before(last.next):
		return false
	}
	last.key, last.writing, last.next = key, true, time.Time{}
	return true
}

func (p *mountPolicies) finish(id string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	last := p.tried[id]
	last.writing = false
	var alert *indi.AlertError
	if err != nil && !errors.As(err, &alert) {
		last.wait = min(max(2*last.wait, reconnectFirst), reconnectLimit)
		last.next = time.Now().Add(last.wait)
	}
}

// forget drops the writes of the mounts that need none now, such as one
// that disconnected. A due time that no pass acts on would make
// keepLocks spin.
func (p *mountPolicies) forget(needed map[string]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	maps.DeleteFunc(p.tried, func(id string, last *policyWrite) bool { return !needed[id] && !last.writing })
}

// due returns the earliest next write, or the zero time.
func (p *mountPolicies) due() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	var due time.Time
	for _, last := range p.tried {
		if !last.next.IsZero() && (due.IsZero() || last.next.Before(due)) {
			due = last.next
		}
	}
	return due
}
