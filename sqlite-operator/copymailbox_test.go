package main

import (
	"errors"
	"testing"
	"time"
)

func TestAMailboxIsBoundedForEachPeer(t *testing.T) {
	b := newMailbox()
	half := make([]byte, inboundBytes/2)
	equal(t, b.receive("a", half), true)
	equal(t, b.receive("a", half), true)
	equal(t, b.receive("a", []byte("x")), false)
	equal(t, b.receive("b", []byte("x")), true)
	w := b.take(1)
	equal(t, len(w.in), 1)
	equal(t, w.more, true)
	equal(t, b.receive("a", half), true)
	equal(t, len(b.take(10).in), 3)
	equal(t, len(b.bytes), 0)
}

func TestOnlyTheLastFactsCount(t *testing.T) {
	b := newMailbox()
	b.want(&wants{facts: facts{Copies: 1}})
	b.want(&wants{facts: facts{Copies: 2}})
	equal(t, b.take(1).wants.facts.Copies, 2)
	equal(t, b.take(1).wants == nil, true)
}

// TestARequestOutlivesAnErrorOfTheCopy has two requests in one turn, and the
// first one makes the agent open the copy again.
func TestARequestOutlivesAnErrorOfTheCopy(t *testing.T) {
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	busy, release, answered := make(chan bool), make(chan bool), make(chan bool)
	a.ask(func(*live) error { close(busy); <-release; return nil })
	<-busy
	a.ask(func(*live) error { return errors.New("an error of the test") })
	a.ask(func(*live) error { close(answered); return nil })
	close(release)
	select {
	case <-answered:
	case <-time.After(within):
		t.Fatal("nobody answers the second request")
	}
}
