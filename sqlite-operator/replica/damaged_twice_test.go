package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// A peer that did not have a damaged row can have the edit that a program made
// of the row since. When that edit is damaged too, the copy asks the peer again.
func TestARowThatIsDamagedTwiceComesFromAPeer(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.cut("c", "a", "b")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.tick(1_000) // to seal
	l.deliver()
	flip := func(name string) {
		if flipped, err := l.nodes[name].disk.Flip(play(1), simulate.Contents, 1); !flipped || err != nil {
			t.Fatalf("flipped %v, error %v", flipped, err)
		}
	}
	flip("a")
	flip("b")
	l.scrub("a") // b has no whole version, and c is away
	l.deliver()
	l.write("a", 1, value(20))
	l.wake("a")
	l.deliver()
	l.want(1, 20, "a", "b")
	l.compare("a", "b") // seals the edit before the next tick
	l.deliver()
	flip("a")
	l.scrub("a")
	l.deliver()
	l.join("c", "a", "b")
	l.deliver()
	l.want(1, 20, "a", "b", "c")
}

// The number of the leaf of a row is damaged, and the agent starts again before
// a scrub finds it. The fingerprint of the wrong leaf has the old checksum
// then, and the next version has to take it out.
func TestAnEditTakesTheOldChecksumOutOfTheWrongLeaf(t *testing.T) {
	for name, then := range map[string]func(*lab){
		"of a program": func(l *lab) {
			l.write("a", 1, value(2))
			l.tick(1_000)
			l.tick(1_000)
		},
		"of a peer, over one that has no checksum yet": func(l *lab) {
			l.connectAll()
			l.deliver()
			l.write("a", 1, value(2))
			l.now++
			l.write("b", 1, value(3))
			l.wake("b")
			l.deliver()
			l.want(1, 3, "a")
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "a", "b")
			l.write("a", 1, value(1))
			l.wake("a")
			l.deliver()
			l.tick(1_000)
			if flipped, err := l.nodes["a"].disk.Flip(play(1), simulate.Leaf, 3); err != nil || !flipped {
				t.Fatalf("flipping a bit: %v, %v", flipped, err)
			}
			l.start("a")
			then(l)
			l.wake("a")
			l.tick(1_000)
			built, err := replica.Open(l.nodes["a"].store, 1, replica.Config{})
			l.must(err)
			if got, want := l.nodes["a"].copy.Root(), built.Root(); got != want {
				t.Errorf("got the fingerprint %x, and the rows have %x", got, want)
			}
		})
	}
}
