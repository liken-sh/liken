package replica_test

import "testing"

// TestACopyThatWentBackHasANewSiteAfterACrash stops the agent right after the
// event in which a peer showed that the file is an older one. The next edits must
// not use numbers that the edits before the image have.
func TestACopyThatWentBackHasANewSiteAfterACrash(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.connectAll()
	l.deliver()
	image, err := l.nodes["a"].disk.Image()
	l.must(err)
	for v := range int64(8) {
		l.write("a", 1, value(v+2))
	}
	l.wake("a")
	l.deliver()
	// Another node has an edit on top of those, and nobody has seen it yet.
	for _, other := range []string{"a", "b"} {
		l.take("c")(l.nodes["c"].copy.Disconnected(l.now, other))
		l.take(other)(l.nodes[other].copy.Disconnected(l.now, "c"))
	}
	l.now += 1000
	l.write("c", 1, value(20))
	l.now -= 900

	l.must(l.nodes["a"].disk.Restore(image))
	l.start("a")
	site := l.state("a").Site
	l.take("a")(l.nodes["a"].copy.Connected(l.now, "b"))
	l.take("b")(l.nodes["b"].copy.Connected(l.now, "a"))
	l.deliver()
	l.start("a")
	if got := l.state("a").Site; got == site {
		t.Errorf("the copy still has the site %d", site)
	}
	l.write("a", 1, value(30))
	l.connectAll()
	l.deliver()

	l.want(1, 20, "a", "b", "c")
	if n := l.lostRecords("a"); n == 0 {
		t.Error("the edit on a is gone, and no lost record has it")
	}
}
