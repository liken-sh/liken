package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// A pass of the scrub took a new site at its first row with no version. An edit
// under that site loses its version in the same pass. The copy becomes whole
// again, and then a peer that was away sends that edit.
func TestTheEndOfWholeIsTold(t *testing.T) {
	l := newMixedLab(t, 2, []string{"a", "b"}, "a", "b", "c")
	link := func(x, y string, up bool) {
		for _, p := range [][2]string{{x, y}, {y, x}} {
			if up {
				l.take(p[0])(l.nodes[p[0]].copy.Connected(l.now, p[1]))
			} else {
				l.take(p[0])(l.nodes[p[0]].copy.Disconnected(l.now, p[1]))
			}
		}
		l.deliver()
	}
	link("a", "b", false)
	link("b", "c", false)
	stray := func(id int64) {
		if added, err := l.nodes["a"].disk.Stray(play(id), []replica.Column{{Name: "position", Value: value(1)}}); err != nil || !added {
			t.Fatal(added, err)
		}
	}
	stray(1)
	stray(6)
	until := func(n int64) {
		for range 20 {
			if l.nodes["a"].copy.Doubtful()["plays"] < n {
				out, _, err := l.nodes["a"].copy.Scrub(l.now, 1)
				l.take("a")(out, err)
			}
		}
	}
	until(1)
	l.deliver()
	l.now += 10
	// With its checksum in the store, the copy would notice the loss at once.
	l.nodes["a"].locked = true
	l.write("a", 3, value(7))
	l.wake("a")
	l.deliver()
	l.nodes["a"].locked = false
	l.want(3, 7, "c")
	link("a", "c", false)
	if lost, err := l.nodes["a"].disk.(interface {
		Lose(replica.Key, simulate.Lost) (bool, error)
	}).Lose(play(3), simulate.LostVersion); err != nil || !lost {
		t.Fatal(lost, err)
	}
	l.scrub("a") // its version is not among the ones it reads in this pass
	l.deliver()
	link("a", "b", true) // the comparison with the other durable copy
	l.take("a")(l.nodes["a"].copy.SetWhole(l.now))
	if !l.state("a").Whole {
		t.Fatal("the copy is not whole before the last link")
	}
	told := false
	for _, p := range [][2]string{{"a", "c"}, {"c", "a"}} {
		l.take(p[0])(l.nodes[p[0]].copy.Connected(l.now, p[1]))
	}
	for len(l.sent) > 0 {
		was := l.state("a").Whole
		l.deliverOne()
		told = told || was && !l.state("a").Whole && l.nodes["a"].notWhole
	}
	if l.state("a").Whole || !told {
		t.Errorf("the copy is whole: %v, and the event that ended it said so: %v", l.state("a").Whole, told)
	}
}
