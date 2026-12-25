package replica_test

import "testing"

// One event of a scrub checks one page of the lost records.
func TestAScrubChecksTheLostRecordsInPages(t *testing.T) {
	const records = 20
	l := newLab(t, "a", "b")
	l.cut("a", "b")
	for i := range int64(records) {
		l.write("a", i, value(1))
	}
	l.now++
	for i := range int64(records) {
		l.write("b", i, value(2))
	}
	l.join("a", "b")
	l.deliver()
	for _, i := range []int{0, 7, records - 1} {
		if flipped, err := l.nodes["a"].disk.FlipLost(i, 3); !flipped || err != nil {
			t.Fatalf("flipped %v, error %v", flipped, err)
		}
	}
	events := 0
	for whole := false; !whole; events++ {
		out, end, err := l.nodes["a"].copy.Scrub(l.now, 4)
		l.take("a")(out, err)
		whole = end
	}
	// Five pages of rows come before the five of records. The last page of the
	// one and the first page of the other are in one event.
	if want := 9; events != want {
		t.Errorf("the scrub took %d events, want %d", events, want)
	}
	if n := l.lostRecords("a"); n != records-3 {
		t.Errorf("after the scrub the copy has %d lost records, want %d", n, records-3)
	}
	l.tick(10_000)
	l.deliver()
	if n := l.lostRecords("a"); n != records {
		t.Errorf("after a comparison the copy has %d lost records, want %d", n, records)
	}
}
