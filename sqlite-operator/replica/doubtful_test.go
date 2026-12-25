package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// Nobody has the true contents, so the damaged ones are on every node. When a
// disk damages the row again, the whole version of the peers must win.
func TestTheFirstOfTwoDamagedVersionsStays(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(2))
	l.wake("a")
	l.sent = nil
	l.tick(2_000)
	l.sent = nil
	l.damage("a", 1)
	l.scrub("a")
	l.connectAll()
	l.deliver()
	l.want(1, 10, "a", "b", "c")
	for _, name := range []string{"b", "a"} {
		l.tick(2_000)
		l.damage(name, 1)
		l.scrub(name)
		l.deliver()
		l.want(1, 10, "a", "b", "c")
	}
}

// A program writes on top of the damaged contents. Its edit wins against the true
// ones, which are in the lost records because the program did not see them.
func TestAnEditOnDamagedContentsWins(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.tick(2_000)
	l.deliver()
	l.cut("a", "b")
	l.cut("a", "c")
	l.damage("a", 1)
	l.scrub("a")
	l.write("a", 1, value(5))
	l.wake("a")
	l.connectAll()
	l.deliver()
	l.want(1, 5, "a", "b", "c")
	for _, name := range l.names {
		if got := l.lostRecords(name); got == 0 {
			t.Errorf("%s has no record of the true contents", name)
		}
	}
}

// The older version is a deletion.
func TestADeletionReplacesDamagedContents(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("b", 1, value(1))
	if _, err := l.nodes["b"].disk.Edit(l.now+1, play(1), true, nil); err != nil {
		t.Fatal(err)
	}
	l.wake("b")
	l.deliver()
	l.cut("a", "b")
	l.cut("a", "c")
	l.now += 10
	l.write("a", 1, value(2))
	l.wake("a")
	l.tick(2_000)
	l.damage("a", 1)
	l.scrub("a")
	l.connectAll()
	l.deliver()
	for _, name := range l.names {
		if got := l.version(name, 1); !got.Dead || got.Doubtful() {
			t.Errorf("%s has %+v, want the deletion", name, got)
		}
	}
}

// A comparison with a copy that has a doubtful version does not count for a program
// that wants every durable edit.
func TestACopyWithDamagedContentsIsNotWhole(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	l.wake("a")
	l.take("a")(l.nodes["a"].copy.SetWhole(l.now))
	l.sent = nil
	l.tick(2_000)
	l.damage("a", 1)
	l.scrub("a")
	if l.state("a").Whole {
		t.Error("the copy is whole and its contents are damaged")
	}
	l.connectAll()
	l.take("b")(l.nodes["b"].copy.Compare(l.now, "a"))
	var got []replica.Compared
	for len(l.sent) > 0 {
		s := l.sent[0]
		l.sent = l.sent[1:]
		out, err := l.nodes[s.to].copy.Receive(l.now, s.from, s.Message)
		l.take(s.to)(out, err)
		if s.to == "b" {
			got = append(got, out.Compared...)
		}
	}
	if len(got) == 0 || got[len(got)-1].Whole {
		t.Errorf("the comparisons are %+v, want one with a copy that is not whole", got)
	}
}

// An older edit of the same copy takes the place of a damaged later one, and then
// a program writes. That program did not see the damaged edit, which a peer has.
func TestAnEditDoesNotClaimADamagedEditOfItsOwnCopy(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.cut("a", "b")
	l.write("a", 1, value(2))
	l.wake("a")
	l.deliver() // c has it
	l.cut("a", "c")
	l.cut("b", "c")
	l.tick(2_000)
	l.damage("a", 1)
	l.scrub("a")
	l.join("a", "b")
	l.deliver()
	l.want(1, 1, "a")
	l.write("a", 1, value(5))
	l.wake("a")
	l.connectAll()
	l.deliver()
	l.want(1, 5, "a", "b", "c")
	for _, name := range l.names {
		if got := l.lostRecords(name); got != 2 {
			t.Errorf("%s has %d lost records, want the damaged contents and the edit that c had", name, got)
		}
	}
}

// wantDoubtful checks how many rows a copy calls doubtful, also after it starts again.
func (l *lab) wantDoubtful(want int64, names ...string) {
	l.t.Helper()
	for _, name := range names {
		if got := l.nodes[name].copy.Doubtful()["plays"]; got != want {
			l.t.Errorf("%s says that %d rows are doubtful, want %d", name, got, want)
		}
	}
}

// lose damages the only copy of an edit, so a and b have a doubtful row.
func (l *lab) lose(id int64) {
	l.write("a", id, value(2))
	l.wake("a")
	l.sent = nil
	l.tick(2_000)
	l.sent = nil
	l.damage("a", id)
	l.scrub("a")
}

// The count is true exactly as long as nobody knows the contents.
func TestTheCountOfDoubtfulRows(t *testing.T) {
	for _, test := range []struct {
		name string
		end  func(*lab)
	}{
		{"a program writes the row", func(l *lab) { l.write("a", 1, value(5)); l.wake("a") }},
		{"a program writes the same contents", func(l *lab) { l.write("a", 1, value(10)); l.wake("a") }},
		{"a program writes it with a clock before 1970", func(l *lab) {
			if _, err := l.nodes["a"].disk.Edit(-5_000_000, play(1), false, []replica.Column{{Name: "position", Value: value(5)}}); err != nil {
				l.t.Fatal(err)
			}
			l.wake("a")
		}},
		{"a whole version arrives", func(l *lab) {
			l.write("c", 1, value(5))
			l.wake("c")
			l.join("c", "a", "b")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.lose(1)
			l.lose(2)
			if got := l.nodes["a"].alerts; len(got) != 2 || got[0] != replica.AlertDoubtful {
				t.Errorf("got the alerts %v, want %v for each row", got, replica.AlertDoubtful)
			}
			l.join("a", "b")
			l.deliver()
			l.wantDoubtful(2, "a", "b")
			l.start("a")
			l.wantDoubtful(2, "a")
			l.join("a", "b")
			l.deliver()
			test.end(l)
			l.deliver()
			l.wantDoubtful(1, "a", "b")
		})
	}
}

// A peer has the whole version, so the row is doubtful for a moment only.
func TestARepairedRowIsNotDoubtful(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.tick(2_000)
	l.deliver()
	l.damage("a", 1)
	l.scrub("a")
	l.wantDoubtful(1, "a")
	l.deliver()
	l.wantDoubtful(0, "a", "b", "c")
}

// The clock of the second disk is behind, so its damage is not the later one by the
// time alone.
func TestTheFirstOfTwoDamagedVersionsStaysWithASlowClock(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.lose(1)
	l.connectAll()
	l.deliver()
	l.now -= 1_000_000
	l.damage("b", 1)
	l.scrub("b")
	l.deliver()
	l.want(1, 10, "a", "b", "c")
}

// The edit of a peer takes the place of a damaged one, and then a later edit of this
// copy comes back. That is no sign of an old file.
func TestAnEditThatComesBackAfterDamageIsNoOldFile(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("b", 1, value(1))
	l.wake("b")
	l.deliver()
	l.cut("a", "b")
	l.now += 10
	l.write("a", 1, value(2))
	l.wake("a")
	l.deliver()
	l.tick(2_000)
	l.deliver()
	l.cut("c", "a", "b")
	l.damage("a", 1)
	l.scrub("a")
	l.join("a", "b")
	l.deliver()
	l.want(1, 1, "a")
	l.join("a", "c")
	l.deliver()
	l.want(1, 2, "a", "b", "c")
	if got := l.nodes["a"].alerts; len(got) != 1 || got[0] != replica.AlertDoubtful {
		t.Errorf("got the alerts %v, want only %v", got, replica.AlertDoubtful)
	}
}

// The number of the leaf of a doubtful row is damaged, so the row is in the
// fingerprint of the wrong leaf when a whole version replaces it.
func TestAMisplacedDoubtfulRowLeavesItsLeaf(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.lose(1)
	if flipped, err := l.nodes["a"].disk.Flip(play(1), simulate.Leaf, 3); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.start("a")
	l.write("b", 1, value(5))
	l.wake("b")
	l.connectAll()
	l.deliver()
	l.want(1, 5, "a", "b", "c")
	l.wantTheTreeOfTheRows("a")
}

// b does not have the column of the row yet, so it refuses it, and the same happens in the next
// comparison. When that one began at once, two nodes with a doubtful row did nothing else.
func TestAComparisonThatEndedIncompleteWaitsBeforeTheNext(t *testing.T) {
	l := newLab(t, "a", "b")
	l.cut("a", "b")
	l.write("a", 1, value(1))
	l.wake("a")
	l.tick(2_000)
	b := l.nodes["b"]
	b.store = refusing{b.store}
	b.copy = l.openOn("b", b.store)
	l.take("b")(b.copy.SetPeers(l.now, []replica.Peer{{Name: "a", Durable: true}}))
	l.join("a", "b")
	l.nodes["a"].compared = nil
	l.compare("a", "b") // while the one of the new link is under way
	l.deliver()
	if got := len(l.nodes["a"].compared); got != 1 {
		t.Errorf("a compared %d times in the same moment, want once", got)
	}
	l.tick(5_000)
	l.deliver()
	if got := len(l.nodes["a"].compared); got != 2 {
		t.Errorf("a compared %d times after 5 seconds, want twice", got)
	}
}

// refusing knows no row of a program.
type refusing struct{ replica.Store }

type refusingTx struct{ replica.Tx }

func (s refusing) View(f func(replica.Tx) error) error {
	return s.Store.View(func(tx replica.Tx) error { return f(refusingTx{tx}) })
}

func (s refusing) Update(f func(replica.Tx) error) error {
	return s.Store.Update(func(tx replica.Tx) error { return f(refusingTx{tx}) })
}

func (s refusing) TryUpdate(f func(replica.Tx) error) (bool, error) { return true, s.Update(f) }

func (refusingTx) Knows(replica.Row) bool { return false }
