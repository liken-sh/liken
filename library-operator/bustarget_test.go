package main

// The operator's own client follows its Broker: it dials only while the
// Broker has an address, and dials again at once when the address
// changes.

import (
	"context"
	"net"
	"testing"
	"testing/synctest"
	"time"
)

// targetedBus is a client of a target whose every dial is a pipe to a
// fake broker. dials receives the address of each dial, and brokers the
// broker of each.
func targetedBus(t *testing.T, target *brokerTarget) (<-chan string, <-chan *fakeBroker, <-chan *Bus) {
	t.Helper()
	dials := make(chan string, 8)
	brokers := make(chan *fakeBroker, 8)
	connected := make(chan *Bus, 8)
	bus := newBus("", "library-operator", nil, func(b *Bus) { connected <- b }, nil)
	bus.target = target
	bus.dial = func(context.Context) (net.Conn, error) {
		near, far := net.Pipe()
		t.Cleanup(func() { near.Close(); far.Close() })
		dials <- target.snapshot().address
		brokers <- newFakeBroker(far)
		return near, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { bus.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return dials, brokers, connected
}

func TestTheOperatorsClientDialsOnlyWhileItsBrokerHasAnAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		target := newBrokerTarget(testBrokerName)
		dials, _, connected := targetedBus(t, target)

		time.Sleep(time.Hour)
		synctest.Wait()
		if len(dials) != 0 {
			t.Fatalf("the client dialed %d times in an hour with no address, want none", len(dials))
		}

		target.set(brokerState{found: true, address: testSecureAddress})
		synctest.Wait()

		if got := <-dials; got != testSecureAddress {
			t.Errorf("the client dialed %q, want %s", got, testSecureAddress)
		}
		<-connected
	})
}

func TestTheOperatorsClientDialsANewAddressAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		target := newBrokerTarget(testBrokerName)
		target.set(brokerState{found: true, address: testSecureAddress})
		dials, brokers, connected := targetedBus(t, target)
		<-dials
		first := <-brokers
		<-connected
		start := time.Now()

		target.set(brokerState{found: true, address: "mqtts://bus.media.svc"})
		synctest.Wait()

		if got := <-dials; got != "mqtts://bus.media.svc" {
			t.Errorf("the client dialed %q after the change, want the new address", got)
		}
		<-connected
		if waited := time.Since(start); waited != 0 {
			t.Errorf("the client waited %v before it dialed the new address, want no wait", waited)
		}
		// The session with the old broker ended, so its pipe is closed.
		if _, err := first.conn.Write([]byte{0}); err == nil {
			t.Error("the session with the old address is still open")
		}
	})
}

// A Broker that loses its address ends the session, and the client
// waits for an address with no dial.
func TestTheOperatorsClientStopsWhenItsBrokerLosesItsAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		target := newBrokerTarget(testBrokerName)
		target.set(brokerState{found: true, address: testSecureAddress})
		dials, brokers, connected := targetedBus(t, target)
		<-dials
		first := <-brokers
		<-connected

		target.set(brokerState{found: true})
		time.Sleep(time.Hour)
		synctest.Wait()

		if len(dials) != 0 {
			t.Errorf("the client dialed %d times with no address, want none", len(dials))
		}
		if _, err := first.conn.Write([]byte{0}); err == nil {
			t.Error("the session is still open after the address went")
		}
	})
}

// A set with the state that the target has already changes nothing, so
// a watch event that changes neither field ends no session.
func TestABrokerTargetChangesOnlyOnADifferentState(t *testing.T) {
	target := newBrokerTarget(testBrokerName)
	if !target.set(managedBroker(testSecureAddress)) {
		t.Error("the first state was not a change")
	}
	_, changed := target.current()
	if target.set(managedBroker(testSecureAddress)) {
		t.Error("the same state again was a change")
	}
	select {
	case <-changed:
		t.Error("the same state closed the channel of the change")
	default:
	}
}
