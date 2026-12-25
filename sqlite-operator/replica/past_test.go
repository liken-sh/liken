package replica_test

import "testing"

// A row can change hands more often than a version remembers. The copy that
// wrote the first edit then finds none of its own in the row, passes over the
// row, and counts the peer as having the edit.
func TestALongChainDoesNotHideAnUnsentEdit(t *testing.T) {
	l := newMixedLab(t, 1, []string{"keeper"}, "a", "b", "c", "keeper")
	l.cut("keeper", "a", "b", "c") // the durable node is away for a while

	from := l.state("a").Seq
	l.write("a", 1, value(100))
	st := l.state("a")
	l.wake("a")
	l.deliver()
	for i := range int64(12) { // b and c take turns, and a follows
		l.now++
		name := []string{"b", "c"}[i%2]
		l.write(name, 1, value(200+i))
		l.wake(name)
		l.deliver()
	}
	l.want(1, 211, "a", "b", "c")

	l.join("a", "keeper")
	l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, from, st.Seq))
	// No message was delivered since the keeper came back.
	if got := l.nodes["a"].answers; len(got) != 0 && l.position("keeper", 1) == -1 && l.lostRecords("keeper") == 0 {
		t.Errorf("got the answer %+v, and the only durable disk has neither the row nor a lost record", got[0])
	}
	l.deliver()
	if got := l.nodes["a"].answers; len(got) != 1 {
		t.Errorf("got %d answers after the exchange, want 1", len(got))
	}
}

// The same with a slow keeper whose window is full. Its link never breaks, so
// no comparison follows, and the keeper does not get the row at all.
func TestALongChainReachesASlowPeer(t *testing.T) {
	l := newMixedLab(t, 1, []string{"keeper"}, "a", "b", "c", "keeper")
	// More than the window of the keeper is under way.
	for i := range int64(40) {
		l.write("a", 100+i, blob(90_000))
	}
	l.wake("a")
	held := l.hold("a", "keeper")
	from := l.state("a").Seq
	l.write("a", 1, value(100))
	st := l.state("a")
	l.cut("keeper", "b", "c")
	l.wake("a")
	held = append(held, l.hold("a", "keeper")...)
	for i := range int64(12) {
		l.now++
		name := []string{"b", "c"}[i%2]
		l.write(name, 1, value(200+i))
		l.wake(name)
		held = append(held, l.hold("a", "keeper")...)
	}
	l.want(1, 211, "a", "b", "c")
	l.sent = append(held, l.sent...)
	l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, from, st.Seq))
	l.deliver()
	if got := l.nodes["a"].answers; len(got) != 0 && l.position("keeper", 1) == -1 && l.lostRecords("keeper") == 0 {
		t.Errorf("got the answer %+v, and the only durable disk has neither the row nor a lost record", got[0])
	}
}

// hold delivers everything except what goes from one node to another.
func (l *lab) hold(from, to string) (held []sent) {
	for len(l.sent) > 0 {
		if s := l.sent[0]; s.from == from && s.to == to {
			held = append(held, s)
			l.sent = l.sent[1:]
			continue
		}
		l.deliverOne()
	}
	return held
}
