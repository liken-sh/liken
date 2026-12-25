package replica_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// A copy that only receives rows raises what its peers have without a new row
// to seal, and has to write that number once.
func TestACopyThatOnlyReceivesComesToRest(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	for i := range int64(5) {
		l.write("a", i, value(i))
		l.wake("a")
		l.deliver()
	}
	for _, name := range l.names {
		copy := l.nodes[name].copy
		for range 5 {
			due := copy.Deadline()
			if due == 0 {
				break
			}
			l.now = max(l.now, due)
			l.take(name)(copy.Tick(l.now))
			l.deliver()
		}
		if due := copy.Deadline(); due != 0 {
			t.Errorf("%s asks for another Tick at %d, and now is %d", name, due, l.now)
		}
	}
}

// Each durable copy says once what it has, after nothing changed for a moment.
// Nobody asks, and every disk can go again.
func TestEqualCopiesAnnounceOnce(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	got := map[string]int{}
	for range 20 {
		l.tick(1_000)
		for len(l.sent) > 0 {
			s := l.sent[0]
			got[fmt.Sprintf("%s to %s: %T", s.from, s.to, s.Body)]++
			l.deliverOne()
		}
	}
	want := map[string]int{}
	for _, link := range []string{"a to b", "a to c", "b to a", "b to c", "c to a", "c to b"} {
		want[link+": replica.Announce"] = 1
	}
	if !maps.Equal(got, want) {
		t.Errorf("got the messages %v, want %v", got, want)
	}
	for _, name := range l.names {
		copy := l.nodes[name].copy
		if safe, err := copy.SafeToRemove(false); err != nil || !safe {
			t.Errorf("%s: SafeToRemove is %v, with the error %v", name, safe, err)
		}
		if due := copy.Deadline(); due != 0 {
			t.Errorf("%s asks for a Tick at %d, and nothing was written since", name, due)
		}
	}
}

// deliverBut delivers every message except the ones that held names, and returns those.
func (l *lab) deliverBut(held func(sent) bool) (kept []sent) {
	l.t.Helper()
	for len(l.sent) > 0 {
		if held(l.sent[0]) {
			kept, l.sent = append(kept, l.sent[0]), l.sent[1:]
			continue
		}
		l.deliverOne()
	}
	return kept
}

// The peer b had both rows and said so, and then it lost its disk. The next life
// of b has only the first row when its old announcement comes at last.
func TestAnAnnouncementOfAnEarlierLifeProvesNothing(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.write("a", 2, value(2))
	l.wake("a")
	late := l.deliverBut(func(s sent) bool { return s.from == "a" && s.to == "c" })
	l.tick(1_000)
	l.tick(2_000)
	old := l.deliverBut(func(s sent) bool { _, ok := s.Body.(replica.Announce); return ok || s.from == "a" && s.to == "c" })
	l.nodes["b"] = &node{disk: newDisk(t)}
	l.start("b")
	l.cut("b", "a")
	l.join("b", "c")
	l.deliver()
	l.want(2, -1, "b", "c")
	l.sent = late
	l.deliverBut(func(s sent) bool { return s.to == "b" })
	l.want(2, 2, "a", "c")
	l.sent = slices.DeleteFunc(old, func(s sent) bool { return s.from != "b" || s.to != "c" })
	if len(l.sent) == 0 {
		t.Fatal("b announced nothing to c")
	}
	l.deliver()
	l.want(2, -1, "b")
	if safe, err := l.nodes["c"].copy.SafeToRemove(false); err != nil || safe {
		t.Errorf("SafeToRemove is %v, with the error %v, and b does not have the last row", safe, err)
	}
}

// The row comes with the answer to a comparison that then stops, so no receipt
// has brought it to the disk before the announcement.
func TestWhatACopyAnnouncesSurvivesAPowerCut(t *testing.T) {
	l := newLab(t, "a", "b")
	l.cut("a", "b")
	l.write("a", 1, value(1))
	l.tick(1_000)
	l.join("a", "b")
	for len(l.sent) > 0 && l.position("b", 1) == -1 {
		if _, ok := l.sent[0].Body.(replica.Push); ok {
			l.sent = l.sent[1:]
			continue
		}
		l.deliverOne()
	}
	l.want(1, 1, "b")
	l.sent = nil
	l.tick(1_000)
	l.tick(1_000)
	if !slices.ContainsFunc(l.sent, func(s sent) bool { _, ok := s.Body.(replica.Announce); return ok && s.from == "b" }) {
		t.Fatal("b announced nothing")
	}
	b := l.nodes["b"]
	l.must(b.disk.PowerCut(0))
	var err error
	b.store, err = b.disk.Open(1)
	l.must(err)
	l.want(1, 1, "b")
}
