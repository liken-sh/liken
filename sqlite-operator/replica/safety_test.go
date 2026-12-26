package replica_test

import (
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

func newDisk(t *testing.T) simulate.Disk {
	t.Helper()
	disk, err := simulate.NewMemory()
	if err != nil {
		t.Fatal(err)
	}
	return disk
}

func TestUnsentEditsStayUnsentAfterARestartAndANewSite(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.tick(1_000)
	l.take("a")(l.nodes["a"].copy.Disconnected(l.now, "b"))
	first := l.now
	l.write("a", 2, value(2))
	l.now++
	l.write("a", 3, value(3))
	l.boot("a")
	got, err := l.nodes["a"].copy.Unsent()
	l.must(err)
	if want := (replica.Unsent{Count: 2, Oldest: first}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestWhenACopyCanGo(t *testing.T) {
	const author = "d"
	arrives := func(l *lab) {
		l.write(author, 5, value(5))
		l.wake(author)
		l.deliver()
	}
	quiet := func(l *lab) {
		l.tick(2_000)
		l.deliver()
	}
	lose := func(l *lab) {
		l.write("a", 6, value(6))
		l.now++
		l.write("b", 6, value(7))
		l.wake("b")
	}
	leaves := func(l *lab) { l.take("a")(l.nodes["a"].copy.Disconnected(l.now, author)) }
	for name, tt := range map[string]struct {
		then          []func(*lab)
		remove, evict bool
	}{
		"the peers have everything": {remove: true, evict: true},
		"an edit has no receipt":    {then: []func(*lab){func(l *lab) { l.write("a", 1, value(9)); l.wake("a") }}},
		"two peers are away": {then: []func(*lab){func(l *lab) {
			l.take("a")(l.nodes["a"].copy.Disconnected(l.now, "b"))
			l.take("a")(l.nodes["a"].copy.Disconnected(l.now, "c"))
		}}},
		"a row of a linked node arrived":              {evict: true, then: []func(*lab){arrives}},
		"no row came for a moment":                    {remove: true, evict: true, then: []func(*lab){arrives, quiet}},
		"its author left":                             {then: []func(*lab){arrives, leaves}},
		"its author left, and two peers have the row": {remove: true, evict: true, then: []func(*lab){arrives, leaves, (*lab).deliver}},
		"its author has another site": {then: []func(*lab){arrives, func(l *lab) {
			l.take(author)(l.nodes[author].copy.NewSite(l.now, 77))
			for l.sent[0].to != "a" {
				l.sent = append(l.sent[1:], l.sent[0])
			}
			l.deliverOne()
		}}},
		"two nodes have the site of the author": {then: []func(*lab){arrives, func(l *lab) {
			l.take("c")(l.nodes["c"].copy.NewSite(l.now, l.state(author).Site))
			l.deliver()
		}}},
		"a lost record of another node arrived": {evict: true, then: []func(*lab){func(l *lab) {
			l.write(author, 5, value(5))
			l.now++
			l.write("b", 5, value(6))
			l.wake(author)
			l.wake("b")
			l.deliver()
		}}},
		"and then no other came for a moment": {remove: true, evict: true, then: []func(*lab){func(l *lab) {
			l.write(author, 5, value(5))
			l.now++
			l.write("b", 5, value(6))
			l.wake(author)
			l.wake("b")
			l.deliver()
		}, quiet}},
		"an edit from here lost, and only this copy has the record": {then: []func(*lab){func(l *lab) {
			lose(l)
			for l.nodes["a"].copy.LostRecords() == 0 {
				l.deliverOne()
			}
		}}},
		"an edit from here lost, and the peers have the record": {evict: true, then: []func(*lab){lose, (*lab).deliver}},
		"and then no other row came for a moment":               {remove: true, evict: true, then: []func(*lab){lose, (*lab).deliver, quiet}},
		"the agent restarted": {then: []func(*lab){arrives, quiet, func(l *lab) {
			l.start("a")
			l.connectAll()
		}}},
		"the agent restarted and compared": {remove: true, evict: true, then: []func(*lab){arrives, quiet, func(l *lab) {
			l.start("a")
			l.connectAll()
			l.deliver()
		}}},
		"a row is damaged": {then: []func(*lab){func(l *lab) {
			for _, name := range l.names {
				_, err := l.nodes[name].disk.Flip(play(1), simulate.Contents, 1)
				l.must(err)
			}
			l.scrub("a")
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c", author)
			l.write("a", 1, value(1))
			l.wake("a")
			l.deliver()
			l.tick(1_000)
			l.deliver()
			for _, then := range tt.then {
				then(l)
			}
			remove, err := l.nodes["a"].copy.SafeToRemove(false)
			l.must(err)
			evict, err := l.nodes["a"].copy.SafeToEvict()
			l.must(err)
			if remove != tt.remove || evict != tt.evict {
				t.Errorf("safe to remove: got %v, want %v; safe to evict: got %v, want %v", remove, tt.remove, evict, tt.evict)
			}
			if mounted, err := l.nodes["a"].copy.SafeToRemove(true); err != nil || mounted {
				t.Errorf("safe to remove while a pod has the copy: got %v and error %v, want false", mounted, err)
			}
		})
	}
}

// A peer sends a row and then loses its disk. Its next life answers the question
// that this copy asked before the row came, so the comparison is complete and
// says nothing about the row.
func TestAPeerThatLostItsDiskDoesNotHaveTheRowsThatItSent(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.take("a")(l.nodes["a"].copy.Connected(l.now, "b"))
	asked := l.sent
	l.sent = nil
	l.write("b", 5, value(5))
	l.wake("b")
	l.deliver()
	l.compare("a", "c")
	l.deliver()
	l.want(5, 5, "a", "c")
	l.nodes["b"] = &node{disk: newDisk(t)}
	l.start("b")
	l.sent = asked
	l.deliver()
	if safe, err := l.nodes["a"].copy.SafeToRemove(false); err != nil || safe {
		t.Errorf("got %v and error %v, and b does not have the row", safe, err)
	}
	l.tick(5_000) // b announces nothing that has the row, so a asks
	l.deliver()
	if safe, err := l.nodes["a"].copy.SafeToRemove(false); err != nil || !safe || l.position("b", 5) != 5 {
		t.Errorf("after a comparison: got %v and error %v, and b has position %d", safe, err, l.position("b", 5))
	}
}

func TestScrubRepairsADamagedRowFromAPeer(t *testing.T) {
	for name, what := range map[string]simulate.Flipped{"contents": simulate.Contents, "checksum": simulate.Checksum} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b")
			l.write("a", 1, value(1))
			l.wake("a")
			l.deliver()
			l.tick(1_000)
			l.deliver()
			flipped, err := l.nodes["b"].disk.Flip(play(1), what, 1)
			if err != nil || !flipped {
				t.Fatalf("flipping a bit: %v, %v", flipped, err)
			}
			l.scrub("b")
			l.deliver()
			l.want(1, 1, "a", "b")
			if got := l.nodes["b"].alerts; len(got) == 0 || got[0] != replica.AlertDoubtful {
				t.Errorf("got the alerts %v, want %v", got, replica.AlertDoubtful)
			}
		})
	}
}

func TestAScrubStopsAndGoesOn(t *testing.T) {
	l := newLab(t, "a", "b")
	for id := range int64(5) {
		l.write("a", id, value(1))
	}
	for i, want := range []bool{false, false, true, false} {
		if _, whole, err := l.nodes["a"].copy.Scrub(l.now, 2); err != nil || whole != want {
			t.Errorf("scrub %d: got %v and error %v, want %v", i, whole, err, want)
		}
	}
}

func TestALostRecordStaysThirtyDaysAndDoesNotComeBack(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	l.now++
	l.write("b", 1, value(2))
	l.wake("a")
	l.wake("b")
	l.deliver()
	l.tick(30 * day)
	l.deliver()
	if a, b := l.lostRecords("a"), l.lostRecords("b"); a != 1 || b != 1 {
		t.Errorf("after 30 days: got %d and %d records, want 1 and 1", a, b)
	}
	// Only one node notices the next day.
	l.now += day
	l.take("a")(l.nodes["a"].copy.Tick(l.now))
	l.compare("a", "b")
	l.deliver()
	if got := l.lostRecords("a"); got != 0 {
		t.Errorf("after 31 days: got %d records, want none", got)
	}
}

// An old image that is copied over the file under a running agent keeps the
// inode, so only the counter in /run can show it. When the copy has passed
// that counter again before the agent looks, nobody notices. The last case
// shows what that costs: the new edit claims to have seen the one that the
// image does not have. This is outside the promise of the design.
func TestAnOldImageOverTheFile(t *testing.T) {
	for name, tt := range map[string]struct {
		notice  bool
		records int
	}{
		"the agent takes a new site": {true, 1},
		"nobody notices":             {false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b")
			l.write("a", 1, value(1))
			image, err := l.nodes["a"].disk.Image()
			l.must(err)
			l.write("a", 1, value(2))
			l.wake("a")
			l.deliver()

			l.must(l.nodes["a"].disk.Restore(image))
			if tt.notice {
				l.boot("a")
			} else {
				l.start("a")
			}
			l.now += 10
			l.write("a", 2, value(3)) // takes the number of the edit that is gone
			l.write("a", 1, value(4))
			l.connectAll()
			l.deliver()

			l.want(1, 4, "a", "b")
			l.want(2, 3, "a", "b")
			if a, b := l.lostRecords("a"), l.lostRecords("b"); a != tt.records || b != tt.records {
				t.Errorf("got %d and %d lost records, want %d", a, b, tt.records)
			}
		})
	}
}

// The disk of a node that is not durable can go with its pod. For an eviction it can be the
// place of a row that this node wrote, but it never counts for a removal.
func TestOnlyDurablePeersCountForARemoval(t *testing.T) {
	for name, tt := range map[string]struct {
		durable []string
		want    bool
	}{
		"two durable peers":             {[]string{"a", "b", "c"}, true},
		"one durable peer of the three": {[]string{"a", "b"}, false},
		"no durable peer":               {[]string{"a"}, false},
	} {
		for _, author := range []string{"a", "d"} {
			t.Run(name+" and a row of "+author, func(t *testing.T) {
				l := newMixedLab(t, 2, tt.durable, "a", "b", "c", "d")
				l.write(author, 1, value(1))
				l.wake(author)
				l.deliver()
				l.tick(2_000)
				l.deliver()
				l.want(1, 1, "a", "b", "c", "d")
				if safe, err := l.nodes["a"].copy.SafeToRemove(false); err != nil || safe != tt.want {
					t.Errorf("got %v and error %v, want %v", safe, err, tt.want)
				}
			})
		}
	}
}

// Two durable peers are enough, and the caller can leave out one that does not answer.
func TestOnlyTheNamedPeersCount(t *testing.T) {
	l := newLab(t, "a", "b", "c", "d")
	l.write("a", 1, value(1))
	l.connectAll()
	l.wake("a")
	l.deliver()
	l.nodes["a"].copy.Disconnected(l.now, "d")
	for _, tt := range []struct {
		named []string
		want  bool
	}{
		{[]string{"b", "c", "d"}, true},
		{[]string{"b", "c"}, true},
		{[]string{"b", "d"}, false}, // d is not linked
		{[]string{"b"}, false},
		{nil, false},
	} {
		held, err := l.nodes["a"].copy.HeldBy(func(peer string) bool { return slices.Contains(tt.named, peer) })
		if err != nil || held != tt.want {
			t.Errorf("%v: got %v and error %v, want %v", tt.named, held, err, tt.want)
		}
	}
}
