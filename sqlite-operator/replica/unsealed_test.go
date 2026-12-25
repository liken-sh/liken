package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// Damage is in the version of a row, and then a program writes the row again. The
// new version can be one that no edit has, and nobody knows whether its contents
// are damaged. So the version before it comes back.
func TestAnImpossibleVersionGivesWayToTheOneBefore(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	l.tick(2_000)
	l.deliver()
	if flipped, err := l.nodes["a"].disk.Flip(play(1), simulate.Site, 63); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.write("a", 1, value(2))
	l.write("a", 1, value(3))
	l.scrub("a")
	l.deliver()
	l.want(1, 1, "a", "b", "c")
}
