package replica_test

import (
	"flag"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// rows is how many rows the test of an empty copy has. By hand, use a
// million.
var rows = flag.Int64("rows", 20_000, "how many rows an empty copy gets")

func TestAnEmptyCopyGetsEveryRow(t *testing.T) {
	l := newLab(t, "a", "b")
	l.names = []string{"b"} // so that a stays away
	for id := range *rows {
		l.write("a", id, value(id+1))
	}
	l.connectAll()
	l.take("a")(l.nodes["a"].copy.Connected(l.now, "b"))
	for range *rows/10_000 + 10 {
		l.deliver()
		l.take("a")(l.nodes["a"].copy.Tick(l.now)) // the seal of many rows takes more than one event
		l.tick(5_000)
	}
	l.deliver()
	if a, b := l.nodes["a"].copy.Root(), l.nodes["b"].copy.Root(); a != b || a == (replica.Sum{}) {
		t.Errorf("the copies differ after the comparison: %x and %x", a, b)
	}
	if l.largest > 160<<10 {
		t.Errorf("the largest message has %d bytes, want at most 160 KiB", l.largest)
	}
	t.Logf("%d rows took %d bytes, %d for each", *rows, l.bytes, l.bytes/int(*rows))
}

func TestAComparisonOfLargeCopiesIsSmallWhenOneRowDiffers(t *testing.T) {
	l := newLab(t, "a", "b")
	for id := range int64(20_000) {
		l.write("a", id, value(id+1))
	}
	for range 10 {
		l.wake("a")
		l.tick(5_000)
		l.deliver()
	}
	for _, name := range l.names {
		l.take(name)(l.nodes[name].copy.Disconnected(l.now, map[string]string{"a": "b", "b": "a"}[name]))
	}
	l.write("a", 1, value(-1))
	l.bytes = 0
	l.connectAll()
	l.pushes("b") // only the comparison brings the row
	l.deliver()
	l.want(1, -1, "b")
	if l.bytes > 64<<10 {
		t.Errorf("the comparison took %d bytes, want at most 64 KiB", l.bytes)
	}
}

func TestAComparisonCountsEachRowThatDiffersOnce(t *testing.T) {
	l := newLab(t, "a", "b")
	l.write("a", 1, value(1))
	l.write("a", 2, value(1))
	l.wake("a")
	l.deliver()
	l.take("a")(l.nodes["a"].copy.Disconnected(l.now, "b"))
	l.take("b")(l.nodes["b"].copy.Disconnected(l.now, "a"))
	l.now++
	l.write("a", 2, value(2)) // both have the row, and only a has this version
	l.write("a", 3, value(3)) // only a has the row
	l.write("b", 4, value(4)) // only b has the row
	l.write("a", 5, value(5)) // both edited the row, so there is a lost record too
	l.now++
	l.write("b", 5, value(6))
	l.nodes["a"].compared = nil
	l.take("a")(l.nodes["a"].copy.Connected(l.now, "b"))
	// The push arrives late, so the comparison finds every row.
	late := slices.IndexFunc(l.sent, func(s sent) bool { _, ok := s.Body.(replica.Push); return ok })
	push := l.sent[late]
	l.sent = slices.Delete(l.sent, late, late+1)
	l.deliver()
	l.sent = append(l.sent, push)
	l.deliver()
	l.compare("a", "b")
	l.deliver()
	var got []int
	for _, c := range l.nodes["a"].compared {
		got = append(got, c.Rows)
	}
	if want := []int{4, 0}; !slices.Equal(got, want) {
		t.Errorf("got %v rows in the comparisons, want %v", got, want)
	}
}

func TestAComparisonEndsWhileProgramsWrite(t *testing.T) {
	l := newLab(t, "a", "b")
	for id := range int64(5_000) {
		l.write("a", id, value(1))
	}
	l.wake("a")
	l.deliver()
	l.tick(1_000)
	l.deliver()
	begun := l.now
	l.nodes["b"].compared = nil
	l.compare("b", "a")
	for i := int64(0); len(l.nodes["b"].compared) == 0; i++ {
		if i == 200 {
			t.Fatal("the comparison did not end after 200 messages with a write before each")
		}
		l.write("a", i, value(i+2))
		l.wake("a")
		l.deliverOne()
	}
	if got := l.nodes["b"].compared[0]; got.Peer != "a" || got.Begun != begun || !got.Complete {
		t.Errorf("got %+v, want a complete comparison with a that began at %d", got, begun)
	}
}

func TestACopyThatDoesNotKnowAColumnSaysWhatItLeftOut(t *testing.T) {
	l := newLab(t, "a", "b")
	old := newLab(t, "b").nodes["b"]
	disk := newDisk(t)
	l.must(disk.Migrate(0))
	old.disk = disk
	l.nodes["b"] = old
	l.start("b")
	l.connectAll()
	l.deliver()
	_, err := l.nodes["a"].disk.Edit(l.now, play(1), false, []replica.Column{{Name: "rating", Value: value(5)}})
	l.must(err)
	l.wake("a")
	l.deliver()
	if got := old.copy.Unknown(); got != 1 {
		t.Errorf("got %d unknown rows, want 1", got)
	}
	l.must(disk.Migrate(1))
	l.compare("b", "a")
	l.compare("a", "b")
	l.deliver()
	if got := old.copy.Unknown(); got != 0 {
		t.Errorf("got %d unknown rows after the change of the schema, want 0", got)
	}
	if u, err := l.nodes["a"].copy.Unsent(); err != nil || u.Count != 0 {
		t.Errorf("got %+v unsent and error %v, want none", u, err)
	}
}
