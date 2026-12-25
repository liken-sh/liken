package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// The answers of a comparison name no version that no site could have written.
func TestAnAnswerListsNoImpossibleVersion(t *testing.T) {
	for name, flip := range map[string]struct {
		part simulate.Flipped
		bit  int
	}{"time": {simulate.At, 62}, "site": {simulate.Site, 63}, "number": {simulate.N, 63}} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b")
			l.write("a", 1, value(5))
			l.wake("a")
			l.deliver()
			l.tick(2_000)
			l.deliver()
			if flipped, err := l.nodes["a"].disk.Flip(play(1), flip.part, flip.bit); !flipped || err != nil {
				t.Fatalf("flipped %v, error %v", flipped, err)
			}
			l.write("b", 2, value(6)) // so that the two copies differ
			ask := replica.AskVersions{Request: 1}
			ask.Leaves = append(ask.Leaves, play(1).Leaf())
			out, err := l.nodes["a"].copy.Receive(l.now, "b", replica.Message{Session: 9, Token: 9, Body: ask})
			l.must(err)
			for _, s := range out.Sends {
				if m, ok := s.Message.Body.(replica.TellVersions); ok {
					for _, leaf := range m.Leaves {
						for _, listed := range leaf.Listed {
							t.Errorf("the answer lists %+v", listed.Stamp)
						}
					}
				}
			}
			l.take("a")(out, err)
			l.deliver()
			l.want(1, 5, "a", "b")
		})
	}
}

// A damaged record does not hide the ones after it from the peer.
func TestADamagedLostRecordHidesNoOther(t *testing.T) {
	l := newLab(t, "a", "b")
	l.cut("a", "b")
	for i := range int64(20) {
		l.write("a", i, value(1))
	}
	l.now++
	for i := range int64(20) {
		l.write("b", i, value(2))
	}
	l.join("a", "b")
	l.deliver()
	if a, b := l.lostRecords("a"), l.lostRecords("b"); a != 20 || b != 20 {
		t.Fatalf("got %d and %d lost records, want 20", a, b)
	}
	for i := range 3 {
		if flipped, err := l.nodes["a"].disk.FlipLost(i*7, 3); !flipped || err != nil {
			t.Fatalf("flipped %v, error %v", flipped, err)
		}
	}
	out, err := l.nodes["a"].copy.Receive(l.now, "b", replica.Message{Session: 9, Token: 9, Body: replica.AskLost{Request: 1, Day: l.now / day}})
	l.must(err)
	if m, ok := out.Sends[0].Message.Body.(replica.TellLost); !ok || len(m.Records) != 17 || m.More {
		t.Errorf("got %+v, want the 17 whole records in one answer", out.Sends[0].Message.Body)
	}
	l.scrub("a")
	l.tick(10_000)
	l.deliver()
	if a := l.lostRecords("a"); a != 20 {
		t.Errorf("after a scrub and a comparison the copy has %d lost records, want 20", a)
	}
}

// An answer that cannot name every overwritten row says how many it left out.
func TestAnAnswerSaysThatItIsIncomplete(t *testing.T) {
	const rows = 300
	l := newMixedLab(t, 1, []string{"keeper"}, "a", "b", "keeper")
	l.cut("a", "b") // the winner is b's, and b does not reach a
	l.now += 1000
	for i := range int64(rows) {
		l.write("b", i, value(1))
	}
	l.wake("b")
	l.deliver()
	l.now -= 1000
	from := l.state("a").Seq
	for i := range int64(rows) {
		l.write("a", i, value(2))
	}
	l.wake("a")
	l.deliver()
	l.wait("a", 1, from)
	l.deliver()
	got := l.nodes["a"].answers
	if len(got) != 1 {
		t.Fatalf("got %d answers, want 1", len(got))
	}
	if named, unnamed := len(got[0].Overwritten), got[0].Unnamed; named+unnamed != rows || unnamed == 0 {
		t.Errorf("the answer names %d rows and leaves out %d, want %d together", named, unnamed, rows)
	}
}
