package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// A program waits for everything that the copy has, as after a change of the site.
// Its row has the value that it wrote, and an edit of another node brought it. Only a
// comparison proves that a second durable copy has that edit too: the counter that
// the others confirm is about the edits of this node.
func TestAWaitForEverythingWaitsForTheRowsOfOtherNodes(t *testing.T) {
	l := newMixedLab(t, 2, []string{"a", "b"}, "a", "b", "writer")
	l.cut("b", "a", "writer")
	l.write("writer", 1, value(1))
	l.wake("writer")
	l.deliver()
	l.want(1, 1, "a")
	l.join("b", "a")
	l.sent = nil // b comes back, and lacks the row
	seq := l.state("a").Seq
	l.wait("a", 1, seq)
	l.deliverBut(func(s sent) bool { return s.from == "b" })
	if got := l.nodes["a"].answers; len(got) != 0 {
		t.Errorf("got the answers %+v while only one durable copy has the row", got)
	}
}

// Such a wait does not depend on a quiet moment: it asks for the comparison itself.
func TestAWaitForEverythingIsAnsweredWhileOthersWrite(t *testing.T) {
	l := newMixedLab(t, 2, []string{"a", "b"}, "a", "b", "writer")
	for i := range int64(5) {
		l.write("writer", i, value(1))
		l.wake("writer")
		l.deliver()
		l.wait("a", uint64(i), l.state("a").Seq)
		l.deliver()
		if got := l.nodes["a"].answers; len(got) != int(i)+1 || got[i].Err != nil {
			t.Fatalf("got the answers %+v, want %d with no error", got, i+1)
		}
		l.now += 10
	}
	l.want(1, 1, "b")
}

// others makes a cluster in which the durable copies a and b have a row of the
// writer, and a does not know whether b has it.
func others(t *testing.T) *lab {
	l := newMixedLab(t, 2, []string{"a", "b"}, "a", "b", "writer")
	l.write("writer", 1, value(1))
	l.wake("writer")
	l.deliver()
	l.sent = nil
	return l
}

func waitForEverything(l *lab, id uint64) {
	l.wait("a", id, l.state("a").Seq)
}

// comparisons counts the ones that a began with b, of the messages under way.
func comparisons(l *lab) (count int) {
	for _, s := range l.sent {
		if _, ok := s.Body.(replica.AskRoot); ok && s.from == "a" && s.to == "b" {
			count++
		}
	}
	return count
}

func TestManyWaitsForEverythingShareAComparison(t *testing.T) {
	l := others(t)
	for id := range uint64(100) {
		waitForEverything(l, id)
	}
	if got := comparisons(l); got != 1 {
		t.Errorf("a began %d comparisons, want 1", got)
	}
	begun := 0
	for len(l.sent) > 0 {
		begun += comparisons(&lab{sent: l.sent[:1]})
		l.deliverOne()
	}
	if got := l.nodes["a"].answers; len(got) != 100 || begun > 2 {
		t.Errorf("%d waits are answered after %d comparisons, want 100 after at most 2", len(got), begun)
	}
}

func TestAWaitForEverythingNeedsNoNewProof(t *testing.T) {
	l := others(t)
	l.compare("a", "b")
	l.deliver()
	l.write("a", 2, value(1))
	l.wake("a")
	l.deliver()
	waitForEverything(l, 1)
	if got := l.nodes["a"].answers; len(got) != 1 || len(l.sent) != 0 {
		t.Errorf("got the answers %+v and %d messages, want an answer at once and no message", got, len(l.sent))
	}
}

// The writer never stops, so the copies are never the same for long.
func TestAWaitForEverythingEndsWhileRowsComeAllTheTime(t *testing.T) {
	l := others(t)
	waitForEverything(l, 1)
	begun, steps := 0, 0
	for ; len(l.nodes["a"].answers) == 0 && steps < 1_000; steps++ {
		l.now++
		l.write("writer", int64(steps%50), value(int64(steps+2)))
		l.wake("writer")
		for range 5 {
			if len(l.sent) > 0 {
				begun += comparisons(&lab{sent: l.sent[:1]})
				l.deliverOne()
			}
		}
	}
	if len(l.nodes["a"].answers) != 1 || begun > 4 {
		t.Errorf("after %d edits and %d comparisons the answers are %+v, want one after at most 4", steps, begun, l.nodes["a"].answers)
	}
	t.Logf("answered after %d edits of another node, with %d comparisons", steps, begun)
}

func TestAWaitForEverythingWaitsForThePeerThatIsAway(t *testing.T) {
	l := others(t)
	l.cut("a", "b")
	waitForEverything(l, 1)
	for range 100 {
		l.tick(60_000)
		if got := comparisons(l); got != 0 {
			t.Fatalf("a began %d comparisons with a peer that is away", got)
		}
		l.deliver()
	}
	if got := l.nodes["a"].answers; len(got) != 0 {
		t.Fatalf("got the answers %+v with one durable copy in reach", got)
	}
	l.join("a", "b")
	l.deliver()
	if got := l.nodes["a"].answers; len(got) != 1 || got[0].Err != nil {
		t.Errorf("got the answers %+v after the link came back, want one", got)
	}
}

// One comparison is incomplete, because b has a damaged row at that moment. b repairs
// it at once. The writer goes on all the time. Does the wait end?
func TestAWaitForEverythingEndsAfterAnIncompleteComparison(t *testing.T) {
	for name, damaged := range map[string]bool{"a healthy row on b": false, "a damaged row on b": true} {
		t.Run(name, func(t *testing.T) {
			l := newMixedLab(t, 2, []string{"a", "b"}, "a", "b", "writer")
			l.write("writer", 1, value(1))
			l.wake("writer")
			l.deliver()
			l.write("b", 30, value(1))
			l.take("b")(l.nodes["b"].copy.Disconnected(l.now, "a"))
			l.take("b")(l.nodes["b"].copy.Disconnected(l.now, "writer"))
			l.tick(2_000) // the row gets its checksum
			l.sent = nil
			if damaged {
				l.damage("b", 30)
			}
			waitForEverything(l, 1)
			l.deliver()
			l.take("b")(l.nodes["b"].copy.Connected(l.now, "a"))
			l.take("b")(l.nodes["b"].copy.Connected(l.now, "writer"))
			l.deliver()
			busy(l, 600)
			if len(l.nodes["a"].answers) == 0 {
				t.Error("no answer in 10 minutes")
			}
		})
	}
}

// busy lets the writer write once a second until the wait has its answer.
func busy(l *lab, most int) {
	for seconds := 0; len(l.nodes["a"].answers) == 0 && seconds < most; seconds++ {
		l.write("writer", int64(seconds%20), value(int64(seconds+2)))
		l.wake("writer")
		l.deliver()
		l.tick(1_000)
		l.deliver()
	}
}

// b becomes durable while the wait is open. Nothing is damaged.
func TestAWaitEndsWhenAPeerBecomesDurable(t *testing.T) {
	l := newMixedLab(t, 2, []string{"a"}, "a", "b", "writer")
	l.write("writer", 1, value(1))
	l.wake("writer")
	l.deliver()
	waitForEverything(l, 1)
	l.deliver()
	l.take("a")(l.nodes["a"].copy.SetPeers(l.now, []replica.Peer{{Name: "b", Durable: true}, {Name: "writer"}}))
	l.deliver()
	busy(l, 600)
	if len(l.nodes["a"].answers) == 0 {
		t.Error("no answer in 10 minutes")
	}
}

// a does not know a column yet that b has. b has every row that a has.
func TestAWaitForEverythingEndsWithAnOlderSchemaHere(t *testing.T) {
	l := newMixedLab(t, 2, []string{"a", "b"}, "a", "b", "writer")
	disk, err := simulate.NewMemory()
	l.must(err)
	l.must(disk.Migrate(0))
	l.nodes["a"].disk = disk
	l.start("a")
	l.take("a")(l.nodes["a"].copy.SetPeers(l.now, []replica.Peer{{Name: "b", Durable: true}, {Name: "writer"}}))
	l.connectAll()
	l.deliver()
	_, err = l.nodes["b"].disk.Edit(l.now, play(40), false, []replica.Column{{Name: "rating", Value: value(5)}})
	l.must(err)
	l.wake("b")
	l.deliver()
	l.write("writer", 1, value(1))
	l.wake("writer")
	l.deliver()
	l.want(1, 1, "a", "b")
	waitForEverything(l, 1)
	l.deliver()
	for range 600 {
		l.tick(1_000)
		l.deliver()
	}
	if len(l.nodes["a"].answers) == 0 {
		t.Error("no answer, and b has every row of a")
	}
}

// A push of this node is under way at every moment, because its own program writes
// all the time and the link is slow.
func TestAWaitForEverythingEndsWhileThisNodeWrites(t *testing.T) {
	l := newMixedLab(t, 2, []string{"a"}, "a", "b", "writer")
	l.write("writer", 1, value(1))
	l.wake("writer")
	l.deliver()
	waitForEverything(l, 1)
	l.write("a", 9, value(1))
	l.wake("a")
	l.take("a")(l.nodes["a"].copy.SetPeers(l.now, []replica.Peer{{Name: "b", Durable: true}, {Name: "writer"}}))
	link := [][]sent{l.sent} // each message takes three steps
	l.sent = nil
	for i := int64(0); len(l.nodes["a"].answers) == 0 && i < 3_000; i++ {
		for _, name := range []string{"a", "writer"} {
			l.write(name, 10+i%20, value(i))
			l.wake(name)
		}
		l.tick(100)
		link = append(link, l.sent)
		l.sent = nil
		if len(link) > 3 {
			l.sent = link[0]
			for range len(link[0]) {
				l.deliverOne()
			}
			link = link[1:]
		}
	}
	if len(l.nodes["a"].answers) != 1 {
		t.Error("no answer in 5 minutes")
	}
}
