package replica_test

import (
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A node was away with an edit that no other node has. It starts again, which gives it
// another site, and then sends that edit. No node writes with the old site any more, so
// only a comparison proves that the edit is on enough nodes. The other nodes write all
// the time, and it still has to come.
func TestAnEvictionIsSafeWhileOtherNodesWrite(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.cut("a", "b", "c")
	l.write("a", 1, value(2))
	l.must(l.nodes["a"].disk.Kill())
	l.boot("a")
	l.connectAll()
	l.deliver()
	safe := map[string]bool{}
	for i := range int64(200) { // a minute
		writer := []string{"b", "c"}[i%2]
		l.write(writer, 10+i%2, value(i+1))
		l.wake(writer)
		l.deliver()
		l.tick(300)
		l.deliver()
		for _, name := range l.names {
			ok, err := l.nodes[name].copy.SafeToEvict()
			l.must(err)
			safe[name] = safe[name] || ok
		}
	}
	for _, name := range l.names {
		if !safe[name] {
			t.Errorf("%s never said that it can be away for a while", name)
		}
	}
}

// Two nodes write to the same row all the time, so each edit of one makes a lost record
// of the other. Such an edit lost to a later one, and the disk stays.
func TestAnEvictionStaysSafeWhileEditsLose(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	for i := range int64(60) {
		l.write("a", 1, value(2*i+1))
		l.now++
		l.write("b", 1, value(2*i+2))
		l.wake("a")
		l.wake("b")
		l.deliver()
		l.tick(500)
		l.deliver()
		for _, name := range l.names {
			if ok, err := l.nodes[name].copy.SafeToEvict(); err != nil || !ok {
				t.Fatalf("after %d edits, %s does not say that it can be away: %v", 2*i+2, name, err)
			}
		}
	}
	if got := l.lostRecords("c"); got < 50 {
		t.Errorf("got %d lost records, want one for each round", got)
	}
}

// A record of a loss that raises no counter: an edit of b on top of one of a arrives and
// loses here. The node e is away and never confirmed the edit of a, so a sends the record.
func TestARecordThatRaisesNoCounterKeepsACopyHere(t *testing.T) {
	l := newLab(t, "a", "b", "c", "d", "e")
	l.cut("e", "a", "b", "c", "d")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.now++
	l.write("b", 1, value(2)) // on top of the edit of a
	l.now++
	l.write("a", 1, value(3)) // does not know that one
	l.wake("b")
	l.wake("a")
	held := l.hold("b", "a")
	before := l.state("a").Seq
	evict, err := l.nodes["a"].copy.SafeToEvict()
	l.must(err)
	if !evict {
		t.Fatal("c and d have everything, and a does not say that it can be away")
	}
	records := l.lostRecords("a")
	for _, s := range held {
		l.sent = append([]sent{s}, l.sent...)
		l.deliverOne()
		if got := l.lostRecords("a"); got > records {
			break
		}
	}
	if got := l.lostRecords("a"); got != records+1 {
		t.Fatalf("got %d lost records on a, want %d", got, records+1)
	}
	if after := l.state("a").Seq; after != before {
		t.Fatalf("the counter went from %d to %d", before, after)
	}
	evict, err = l.nodes["a"].copy.SafeToEvict()
	l.must(err)
	if evict {
		t.Error("a says that it can be away, and it made a record that no peer confirmed")
	}
	l.deliver()
	if evict, err = l.nodes["a"].copy.SafeToEvict(); err != nil || !evict {
		t.Errorf("after the receipts: got %v and error %v, want true", evict, err)
	}
}

// The answers of a comparison wait for other messages, so an old one can arrive after the
// message with the new site of its sender. The copy must not go back to the old site: b
// took the new one because it lost something, and may not have its edits any more.
func TestAnOldAnswerDoesNotBringTheOldSiteBack(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("b", 1, value(1))
	l.wake("b")
	toC := func(s sent) bool { return s.to == "c" || s.from == "c" }
	l.deliverBut(toC) // c does not have the edit
	evict := func() bool {
		t.Helper()
		ok, err := l.nodes["a"].copy.SafeToEvict()
		l.must(err)
		return ok
	}
	if !evict() {
		t.Fatal("the author of the edit is linked, and a cannot be away")
	}
	l.compare("a", "b")
	var old []sent
	l.deliverBut(func(s sent) bool {
		if _, answer := s.Body.(replica.TellRoot); answer && s.from == "b" && s.to == "a" {
			old = append(old, s)
			return true
		}
		return toC(s)
	})
	if len(old) == 0 || !old[0].bulk {
		t.Fatalf("got the answers %+v, want one that waits", old)
	}
	l.take("b")(l.nodes["b"].copy.NewSite(l.now, l.newSite()))
	l.deliverBut(toC)
	if evict() {
		t.Fatal("b has a new site, and a can still be away")
	}
	l.sent = slices.Clone(old)
	l.deliverOne()
	if evict() {
		t.Error("after an old answer of b, a says again that it can be away, and only a has the edit under its old site")
	}
}
