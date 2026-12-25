package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// The index of the leaves and the table have the same checksums, and damage hits one of
// the two.
var disagreements = []struct {
	name string
	part simulate.Flipped
	bit  int
}{
	{"another checksum in the index", simulate.EntrySum, 3},
	{"a row missing in the index", simulate.Entry, 0},
	{"another checksum in the table", simulate.TableSum, 3},
	{"another leaf in the table", simulate.TableLeaf, toALeafOfTheBranch},
}

func (l *lab) flip(name string, id int64, part simulate.Flipped, bit int) {
	l.t.Helper()
	if flipped, err := l.nodes[name].disk.Flip(play(id), part, bit); err != nil || !flipped {
		l.t.Fatalf("damaging the row %d: %v, %v", id, flipped, err)
	}
}

// wantTheIndexOfTheRows wants the index to have the checksums of the table.
func (l *lab) wantTheIndexOfTheRows(name string) {
	l.t.Helper()
	var table, index replica.Sum
	add := func(all *replica.Sum, s replica.Sum) {
		for i := range all {
			all[i] ^= s[i]
		}
	}
	l.must(l.nodes[name].store.View(func(tx replica.Tx) error {
		for leaf := range 1 << 16 {
			if err := tx.LeafSums(uint16(leaf), func(s replica.Sum) { add(&index, s) }); err != nil {
				return err
			}
		}
		return tx.Sums(func(_ uint16, s replica.Sum) { add(&table, s) })
	}))
	if table != index {
		l.t.Errorf("the index of %s has %x, and the table has %x", name, index, table)
	}
}

// The store refuses to change a row that the index does not have, so a copy that did not
// look would fail at each event from then on.
func TestAnEditOfARowThatDiffersFromItsIndexSettles(t *testing.T) {
	for _, d := range disagreements {
		t.Run(d.name, func(t *testing.T) {
			l, _ := settled(t, 3)
			l.flip("a", 1, d.part, d.bit)
			l.write("a", 1, value(9))
			l.wake("a")
			l.deliver()
			l.tick(2_000)
			l.deliver()
			l.want(1, 9, "a", "b")
			l.wantTheIndexOfTheRows("a")
			l.wantTheTreeOfTheRows("a", "b")
		})
	}
}

func TestAMergeOverARowThatDiffersFromItsIndexSettles(t *testing.T) {
	for _, d := range disagreements {
		t.Run(d.name, func(t *testing.T) {
			l, _ := settled(t, 3)
			l.flip("a", 1, d.part, d.bit)
			l.write("b", 1, value(9))
			l.wake("b")
			l.deliver()
			l.tick(2_000)
			l.deliver()
			l.want(1, 9, "a", "b")
			l.wantTheIndexOfTheRows("a")
			l.wantTheTreeOfTheRows("a", "b")
		})
	}
}

// The table is right, so there is nothing to doubt and nothing to compare.
func TestARepairOfTheIndexKeepsTheRows(t *testing.T) {
	for _, d := range disagreements[:2] {
		t.Run(d.name, func(t *testing.T) {
			l, _ := settled(t, 3)
			site := l.state("a").Site
			l.nodes["a"].alerts, l.nodes["a"].compared = nil, nil
			l.flip("a", 1, d.part, d.bit)
			l.write("a", 1, value(9))
			l.wake("a")
			l.tick(2_000)
			l.deliver()
			if n := l.nodes["a"]; len(n.alerts) > 0 || len(n.compared) > 0 || l.state("a").Site != site {
				t.Errorf("got the alerts %v, the comparisons %v, and a new site: %v", n.alerts, n.compared, l.state("a").Site != site)
			}
		})
	}
}

func TestAPeerDoesNotSeeARowInItsIndex(t *testing.T) {
	l := onlyAtA(t, 1)
	l.flip("a", 0, simulate.Entry, 0)
	l.compare("b", "a")
	l.deliver()
	l.wantNoFalseEnd("b", "a", 1)
	l.wantTheIndexOfTheRows("a")
}

func TestACopyDoesNotSeeItsOwnRowInItsIndex(t *testing.T) {
	l := onlyAtA(t, 1)
	l.flip("a", 0, simulate.Entry, 0)
	l.compare("a", "b")
	l.deliver()
	l.wantNoFalseEnd("a", "b", 1)
	l.wantTheIndexOfTheRows("a")
}

func TestARowIsMissingInTheIndexAfterARest(t *testing.T) {
	l := onlyAtA(t, 1)
	l.flip("a", 0, simulate.Entry, 0)
	l.nodes["a"].copy.Rest()
	l.compare("b", "a")
	l.deliver()
	l.wantNoFalseEnd("b", "a", 1)
	l.wantTheIndexOfTheRows("a")
}

// Nobody writes near the row, and the nodes do not compare.
func TestAScrubFindsThatARowIsGone(t *testing.T) {
	l, _ := settled(t, 3)
	l.takeAway("a", 1, simulate.LostBoth)
	l.scrub("a")
	l.deliver()
	l.tick(2_000)
	l.deliver()
	l.want(1, 2, "a", "b")
}

// near finds another key in the leaf of row 0, or only in its branch.
func near(t *testing.T, inLeaf bool) int64 {
	t.Helper()
	for id := int64(1); id < 10_000_000; id++ {
		if a, b := play(0).Leaf(), play(id).Leaf(); a>>8 == b>>8 && (a == b) == inLeaf {
			return id
		}
	}
	t.Fatal("no such key")
	return 0
}

// The edit is of a row that the index has right.
func TestAnEditRepairsTheIndexOfItsNeighbour(t *testing.T) {
	for _, d := range disagreements[:2] {
		t.Run(d.name, func(t *testing.T) {
			l, _ := settled(t, 1)
			l.flip("a", 0, d.part, d.bit)
			l.write("a", near(t, true), value(9))
			l.wake("a")
			l.deliver()
			l.tick(2_000)
			l.deliver()
			l.wantTheIndexOfTheRows("a")
			l.wantTheTreeOfTheRows("a", "b")
		})
	}
}

// Otherwise each load of the branch after a rest would read the checksums of all rows.
func TestALoadOfABranchFindsWhatItsIndexLacks(t *testing.T) {
	l, _ := settled(t, 1)
	id := near(t, false)
	l.write("a", id, value(9))
	l.wake("a")
	l.deliver()
	l.tick(2_000)
	l.deliver()
	l.flip("a", 0, simulate.Entry, 0)
	l.nodes["a"].copy.Rest()
	l.write("b", id, value(10))
	l.wake("b")
	l.deliver()
	l.wantTheIndexOfTheRows("a")
}

// The row did not go away, so the copy keeps its site.
func TestASealOfAMisplacedRowKeepsTheSite(t *testing.T) {
	l, _ := settled(t, 3)
	site := l.state("a").Site
	l.nodes["a"].alerts = nil
	l.flip("a", 1, simulate.TableLeaf, toALeafOfTheBranch)
	l.write("a", 1, value(9))
	l.wake("a")
	l.tick(2_000)
	l.deliver()
	if n := l.nodes["a"]; len(n.alerts) > 0 || l.state("a").Site != site {
		t.Errorf("got the alerts %v, and a new site: %v", n.alerts, l.state("a").Site != site)
	}
}
