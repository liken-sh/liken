package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

// The peer p has a row, and is whole. During a comparison of a, damage takes the
// contents on p, p finds that, tells its leaves, gets the row back from z, and is whole
// again before the last answer. So a may not count p as one that lost nothing.
func TestAPeerThatIsWholeAgainDuringAComparison(t *testing.T) {
	l := newLab(t, "a", "p", "z")
	for _, name := range l.names {
		l.take(name)(l.nodes[name].copy.SetWhole(l.now))
	}
	l.cut("a", "p", "z")
	l.write("z", 1, value(7))
	l.wake("z")
	l.deliver()
	l.want(1, 7, "p", "z")
	l.take("a")(l.nodes["a"].copy.Connected(l.now, "p"))
	l.take("p")(l.nodes["p"].copy.Connected(l.now, "a"))
	l.nodes["a"].compared = nil
	z := func(s sent) bool { return s.from == "z" || s.to == "z" }
	// Of what p sends, a gets only the answers for now. p asks the same of a at the
	// same time, and would send the row with its own comparison.
	own := func(s sent) bool {
		switch s.Body.(type) {
		case replica.TellRoot, replica.TellLeaves, replica.TellVersions, replica.TellRows, replica.TellLost, replica.Receipt:
			return false
		}
		return s.from == "p" && s.to == "a"
	}
	var later, toZ []sent
	until := func(stop func(sent) bool) (found bool) {
		for len(l.sent) > 0 {
			switch s := l.sent[0]; {
			case z(s):
				toZ, l.sent = append(toZ, s), l.sent[1:]
			case own(s):
				later, l.sent = append(later, s), l.sent[1:]
			case stop(s):
				return true
			default:
				l.deliverOne()
			}
		}
		return false
	}
	asksLeaves := func(s sent) bool { _, ok := s.Body.(replica.AskLeaves); return ok && s.from == "a" }
	if !until(asksLeaves) {
		t.Fatal("a asks for no leaves")
	}
	if _, err := l.nodes["p"].disk.Flip(play(1), simulate.Contents, 0); err != nil {
		t.Fatal(err)
	}
	l.scrub("p")
	// The last question of a is AskRoot. Until then it has read the rows.
	asksRoot := func(s sent) bool { _, ok := s.Body.(replica.AskRoot); return ok && s.from == "a" }
	if !until(asksRoot) {
		t.Fatal("a does not ask for the root again")
	}
	waiting := l.sent
	l.sent, toZ = toZ, nil
	for len(l.sent) > 0 {
		if s := l.sent[0]; s.from == "a" || s.to == "a" {
			later, l.sent = append(later, s), l.sent[1:]
			continue
		}
		l.deliverOne()
	}
	l.want(1, 7, "p")
	l.take("p")(l.nodes["p"].copy.SetWhole(l.now))
	l.sent = append(waiting, l.sent...)
	until(func(sent) bool { return len(l.nodes["a"].compared) > 0 })
	if len(l.nodes["a"].compared) == 0 {
		t.Fatal("the comparison of a does not end")
	}
	c := l.nodes["a"].compared[0]
	if c.Complete && c.Whole && l.position("a", 1) != 7 {
		t.Errorf("a counts p as one that lost nothing, and has position %d, want 7", l.position("a", 1))
	}
}
