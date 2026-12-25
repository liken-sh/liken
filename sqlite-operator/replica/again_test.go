package replica_test

import "testing"

// The first damage gives the copy a new site. A program reads its other row again,
// which is whole, and waits for it under that site. Then that row is damaged too.
func TestAProgramThatAskedAgainHearsOfLaterDamage(t *testing.T) {
	l := newLab(t, "a", "b")
	for _, link := range [][2]string{{"a", "b"}, {"b", "a"}} {
		l.take(link[0])(l.nodes[link[0]].copy.Disconnected(l.now, link[1]))
	}
	l.write("a", 1, value(1))
	l.write("a", 2, value(2))
	l.wake("a")
	l.tick(2_000)
	l.damage("a", 1)
	l.scrub("a")
	st := l.state("a")
	l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, st.Site, 0, st.Seq))
	l.damage("a", 2)
	l.scrub("a")
	l.connectAll()
	l.deliver()
	l.wantSiteChanged("a")
}
