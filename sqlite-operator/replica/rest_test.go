package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// counting counts how often the logic reads the checksums of a store.
type counting struct {
	replica.Store
	all, leaves int
}

type countingTx struct {
	replica.Tx
	s *counting
}

func (tx countingTx) Sums(f func(uint16, replica.Sum)) error {
	tx.s.all++
	return tx.Tx.Sums(f)
}

func (tx countingTx) Leaf(leaf uint16, f func(replica.Listed) bool) error {
	tx.s.leaves++
	return tx.Tx.Leaf(leaf, f)
}

func (s *counting) View(f func(replica.Tx) error) error {
	return s.Store.View(func(tx replica.Tx) error { return f(countingTx{tx, s}) })
}

func (s *counting) Update(f func(replica.Tx) error) error {
	return s.Store.Update(func(tx replica.Tx) error { return f(countingTx{tx, s}) })
}

func (s *counting) TryUpdate(f func(replica.Tx) error) (bool, error) { return true, s.Update(f) }

// settled has two copies with the same rows, and counts the reads of the first.
func settled(t *testing.T, rows int64) (*lab, *counting) {
	l := newLab(t, "a", "b")
	for i := range rows {
		l.write("a", i, value(i+1))
	}
	store := &counting{Store: l.nodes["a"].store}
	l.nodes["a"].store = store
	l.nodes["a"].copy = l.openOn("a", store)
	l.take("a")(l.nodes["a"].copy.SetPeers(l.now, []replica.Peer{{Name: "b", Durable: true}}))
	l.connectAll()
	l.deliver()
	for range 10 {
		l.tick(1_000)
		l.deliver()
	}
	store.all, store.leaves = 0, 0
	return l, store
}

func (l *lab) wantTheTreeOfTheRows(names ...string) {
	l.t.Helper()
	for _, name := range names {
		built, err := replica.Open(l.nodes[name].store, 1, replica.Config{})
		l.must(err)
		if got, want := l.nodes[name].copy.Root(), built.Root(); got != want {
			l.t.Errorf("%s has the fingerprint %x, and its rows have %x", name, got, want)
		}
	}
}

func TestACopyAtRestReadsOnlyWhatItNeeds(t *testing.T) {
	const branch = 256 // its leaves
	for _, tt := range []struct {
		name   string
		then   func(*lab)
		all    int
		leaves int // at most
	}{
		{"a comparison with an equal peer", func(l *lab) {
			b := l.nodes["b"].copy
			l.take("a")(l.nodes["a"].copy.Disconnected(l.now, "b"))
			l.take("b")(b.Disconnected(l.now, "a"))
			l.connectAll()
			l.deliver()
		}, 0, 0},
		{"one edit", func(l *lab) { l.write("a", 1, value(1000)) }, 0, branch + 10},
		{"many edits", func(l *lab) {
			for i := range int64(300) {
				l.write("a", i, value(i+1000))
			}
		}, 1, 16*branch + 1000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l, store := settled(t, 2000)
			l.nodes["a"].copy.Rest()
			tt.then(l)
			l.wake("a")
			for range 10 {
				l.deliver()
				l.tick(1_000)
			}
			l.deliver()
			if store.all != tt.all || store.leaves > tt.leaves {
				t.Errorf("read every checksum %d times and %d leaves, want %d times and at most %d", store.all, store.leaves, tt.all, tt.leaves)
			}
			l.wantTheTreeOfTheRows("a", "b")
		})
	}
}

// A row moves to another leaf while the copy rests, and the peer comes back with
// an empty disk. The copy must not say that the peer has the row before it does.
func TestDamageDuringARestHidesNoRow(t *testing.T) {
	for _, tt := range []struct {
		name string
		rows int64
		bit  int
	}{
		{"in the same branch", 4, 3},
		{"to a branch, and each one is read alone", 4, 11},
		{"to a branch, and every checksum is read", 100, 11},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l, _ := settled(t, tt.rows)
			l.nodes["a"].copy.Rest()
			if flipped, err := l.nodes["a"].disk.Flip(play(1), simulate.Leaf, tt.bit); err != nil || !flipped {
				t.Fatalf("flipping a bit: %v, %v", flipped, err)
			}
			l.nodes["b"] = &node{disk: newDisk(t)}
			l.must(l.nodes["b"].disk.Migrate(len(simulate.Schemas) - 1))
			l.start("b")
			l.nodes["a"].compared = nil
			l.connectAll()
			for len(l.sent) > 0 {
				l.deliverOne()
				for _, c := range l.nodes["a"].compared {
					if c.Complete && l.position("b", 1) == -1 {
						t.Fatal("the comparison was complete, and b does not have the row")
					}
				}
			}
			for range 10 {
				l.tick(1_000)
				l.deliver()
			}
			l.want(1, 2, "a", "b")
		})
	}
}

// A damaged number keeps a row in the wrong leaf. An edit moves the row to the right
// one while a comparison is under way, and that leaf looked the same on both nodes.
// The peer does not have the row, so the comparison proves nothing.
func TestAnEditMovesARowToALeafAlreadyCompared(t *testing.T) {
	for _, writer := range []string{"a", "c"} {
		t.Run("written on "+writer, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.cut("b", "a", "c")
			l.write("a", 1, value(1))
			l.wake("a")
			l.deliver()
			l.want(1, 1, "a", "c")
			if flipped, err := l.nodes["c"].disk.Flip(play(1), simulate.Leaf, 11); err != nil || !flipped {
				t.Fatalf("flipping a bit: %v, %v", flipped, err)
			}
			l.start("c")
			l.join("c", "a")
			l.deliver()
			l.join("c", "b")
			told := func(s sent) bool { return is[replica.TellRoot](s) && s.to == "c" }
			for !told(l.sent[0]) {
				l.deliverOne()
			}
			l.deliverOne()
			later := l.sent
			l.sent = nil
			l.now++
			l.write(writer, 1, value(2))
			l.wake(writer)
			l.sent = append(l.sent, later...)
			l.nodes["c"].compared = nil
			for len(l.nodes["c"].compared) == 0 {
				if s := l.sent[0]; s.to == "b" && is[replica.Push](s) {
					l.sent = l.sent[1:]
					continue
				}
				l.deliverOne()
			}
			if got := l.nodes["c"].compared[0]; got.Peer != "b" || got.Complete {
				t.Errorf("got the comparison %+v, want one with b that is not complete", got)
			}
			l.deliver()
			l.tick(60_000)
			l.deliver()
			l.want(1, 2, "a", "b", "c")
		})
	}
}

// A program can wait for the write lock while the copy looks for the rows that moved.
func TestManyMovedRowsAreLeftToTheScrub(t *testing.T) {
	l, store := settled(t, 40)
	for i := range int64(20) {
		if flipped, err := l.nodes["a"].disk.Flip(play(i), simulate.Leaf, 10); err != nil || !flipped {
			t.Fatalf("flipping a bit: %v, %v", flipped, err)
		}
	}
	l.nodes["a"].copy.Rest()
	l.write("a", 0, value(100))
	l.tick(1_000)
	if store.all == 0 || store.leaves > 1_000 {
		t.Errorf("the copy read all checksums %d times and %d leaves, want at least 1 and at most 1000", store.all, store.leaves)
	}
	l.deliver()
	for range 3 {
		l.tick(10_000)
		l.deliver()
	}
	l.want(0, 100, "a", "b")
	for i := int64(1); i < 40; i++ {
		l.want(i, i+1, "a", "b")
	}
}
