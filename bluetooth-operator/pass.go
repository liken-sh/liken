package main

import (
	"os"
	"time"

	"github.com/liken-sh/liken/kubernetes/failurelog"
)

// newFailures returns the log of the failures that a pass repeats. Each one is
// logged once and then once an hour, because a pass tries again every
// backstopInterval for as long as the failure lasts.
func newFailures() *failurelog.Log {
	return failurelog.Lines(DriverName, failurelog.To(os.Stderr))
}

// passes runs the steps of a pass in their order.
type passes struct {
	objects  *inventory
	publish  *publisher
	keep     *bondStore
	restart  *privacyRestart
	failures *failurelog.Log

	readPairedSet pairedSetReader
	readAdapter   adapterAddressReader

	// wake requests another pass.
	wake           func()
	retryScheduled bool
}

// pass runs every step, even when an earlier step fails. A new pairing
// whose slice write failed still has a key that must be stored, and a
// bond that could not be stored does not change the slice.
//
// The object reconcile runs first, because it returns the Peripherals
// that own the bond Secrets, and the devices being unpaired, which must
// leave the slice before their bonds are removed.
func (p *passes) pass() {
	defer p.failures.Done()
	state := p.objects.reconcile()
	published := p.publish.reconcile(p.readPairedSet, p.readAdapter, state.excluded)
	if published {
		p.objects.published()
	}
	bonded := p.keep.persist(p.readAdapter, state.owners, state.unpairing)
	identified := p.keep.persistIdentity(state.adapter)
	persisted := bonded && identified
	// The privacy restart runs last. It deletes this pod, so it waits
	// until a pass has stored every bond and the identity key.
	p.restart.apply(state.adapter, state.privacy, persisted)
	if state.again > 0 {
		// An open pairing window, or an unpair between two of its steps,
		// needs the next pass sooner than the backstop.
		time.AfterFunc(state.again, p.wake)
	}
	if published && persisted && state.ok {
		p.retryScheduled = false
		return
	}
	if p.retryScheduled {
		return
	}
	p.retryScheduled = true
	time.AfterFunc(retryDelay, p.wake)
}
