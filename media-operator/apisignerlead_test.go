//go:build !pod

package main

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/election/electiontest"
)

// A media-api that cannot renew the Lease, for example while the API
// server restarts, stops its signer and competes again. The process
// keeps running, so the recordings that it serves continue.
func TestALostLeaseEndsOnlyTheSignersTerm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := electiontest.New(mediaSignerLease, defaultAPINamespace)
		var mutex sync.Mutex
		var terms int
		campaign := signerCampaign{
			lease:     lease.Config(t),
			namespace: defaultAPINamespace,
			pod:       "media-api-0",
			report:    func(line string) { t.Log(line) },
			term: func(ctx context.Context, mayWrite func() error) bool {
				mutex.Lock()
				terms++
				mutex.Unlock()
				<-ctx.Done()
				return true
			},
		}
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- campaign.run(ctx) }()
		time.Sleep(time.Second)

		lease.Refuse(http.MethodPut, http.StatusServiceUnavailable)
		time.Sleep(election.Duration)
		lease.Allow(http.MethodPut)
		time.Sleep(election.Duration + election.RetryPeriod)
		synctest.Wait()

		mutex.Lock()
		mustMatch(t, terms, 2)
		mutex.Unlock()
		mustMatch(t, lease.Holder() != "", true)
		stop()
		mustSucceed(t, <-done)
		mustMatch(t, lease.Holder(), "")
	})
}

// A term's write guard refuses each write once the Lease is lost, so a
// signer that is still stopping cannot write after another replica
// takes the Lease.
func TestATermWritesOnlyWhileItHoldsTheLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := electiontest.New(mediaSignerLease, defaultAPINamespace)
		guards := make(chan func() error, 2)
		campaign := signerCampaign{
			lease:     lease.Config(t),
			namespace: defaultAPINamespace,
			pod:       "media-api-0",
			report:    func(line string) { t.Log(line) },
			term: func(ctx context.Context, mayWrite func() error) bool {
				guards <- mayWrite
				<-ctx.Done()
				return true
			},
		}
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- campaign.run(ctx) }()
		first := <-guards
		mustSucceed(t, first())

		lease.Refuse(http.MethodPut, http.StatusServiceUnavailable)
		time.Sleep(election.Duration)

		mustFail(t, first())
		stop()
		mustSucceed(t, <-done)
	})
}
