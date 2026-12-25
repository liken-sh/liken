package replica_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// An edit loses, its record is damaged, and a scrub drops the record. A program
// that asks after its edit then still has to hear that it lost.
func TestAProgramHearsOfALossWhoseRecordIsGone(t *testing.T) {
	for _, tt := range []struct {
		name string
		then func(*lab)
	}{
		{"before the scrub", func(*lab) {}},
		{"after the scrub", func(l *lab) { l.scrub("a") }},
		{"after a restart", func(l *lab) {
			l.start("a")
			l.connectAll()
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.write("a", 1, value(1)) // a does not push it before it loses
			l.now++
			l.write("b", 1, value(2))
			l.wake("b")
			l.deliver()
			l.want(1, 2, "a", "b", "c")
			if flipped, err := l.nodes["a"].disk.FlipLost(0, 1); err != nil || !flipped {
				t.Fatalf("flipping a bit: %v, %v", flipped, err)
			}
			tt.then(l)
			st := l.state("a")
			l.take("a")(l.nodes["a"].copy.Wait(l.now, 7, st.Site, 0, 1))
			l.deliver()
			got := l.nodes["a"].answers
			if len(got) != 1 || got[0].Err != nil {
				t.Fatalf("got the answers %+v, want one with no error", got)
			}
			if len(got[0].Overwritten) == 0 && got[0].Unnamed == 0 {
				t.Errorf("got %+v, and the edit lost", replica.Answer(got[0]))
			}
		})
	}
}

// The record of the edit was only on this node, and damaged there. A marker stays
// in its place, so that an agent that starts again also knows of it. It says
// nothing about the edits after it, and it goes when a record of its age goes.
func TestAMarkerStandsForARecordThatNobodyCanRead(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1)) // a does not push it before it loses
	l.now++
	l.write("b", 1, value(2))
	l.wake("b")
	l.deliverBut(func(s sent) bool { return s.from == "a" })
	l.want(1, 2, "a")
	if flipped, err := l.nodes["a"].disk.FlipLost(0, 1); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.scrub("a")
	l.sent = nil
	unnamed := func(id uint64, from int64) int {
		l.nodes["a"].answers = nil
		l.wait("a", id, from)
		l.deliver()
		got := l.nodes["a"].answers
		if len(got) != 1 || got[0].Err != nil {
			t.Fatalf("got the answers %+v, want one with no error", got)
		}
		return got[0].Unnamed
	}
	restart := func() {
		l.start("a")
		l.connectAll()
		l.deliver()
	}
	restart()
	if got := unnamed(1, 0); got != 1 {
		t.Errorf("after a restart the answer counts %d edits with no name, want 1", got)
	}
	if got := l.nodes["a"].copy.LostRecords(); got != 1 {
		t.Errorf("the copy counts %d lost records, want 1", got)
	}
	before := l.state("a").Seq
	l.write("a", 2, value(1))
	l.write("a", 2, value(2)) // so that one number is in no row
	if got := unnamed(2, before); got != 0 {
		t.Errorf("the answer about later edits counts %d with no name, want 0", got)
	}
	l.tick(32 * day)
	l.deliver()
	restart()
	if got := unnamed(3, 0); got != 0 {
		t.Errorf("after 32 days the answer counts %d edits with no name, want 0", got)
	}
}

// A marker on the disk can be damaged too, in any part. The next scrub writes it
// again, as it was.
func TestADamagedMarkerIsWrittenAgain(t *testing.T) {
	for _, test := range []struct {
		name string
		bit  int
	}{
		{"its contents", 0},
		{"its stored checksum", 64},
	} {
		t.Run(test.name, func(t *testing.T) {
			l := newLab(t, "a", "b")
			l.cut("a", "b")
			l.write("a", 1, value(1))
			l.now++
			l.write("b", 1, value(2))
			l.join("a", "b")
			l.deliver()
			l.cut("a", "b")
			for _, bit := range []int{1, test.bit} {
				if flipped, err := l.nodes["a"].disk.FlipLost(0, bit); err != nil || !flipped {
					t.Fatalf("flipping a bit: %v, %v", flipped, err)
				}
				l.scrub("a")
				l.now += day
			}
			l.start("a")
			if got := l.nodes["a"].copy.LostRecords(); got != 1 {
				t.Errorf("after a restart the copy counts %d lost records, want 1", got)
			}
			l.tick(29 * day)
			l.start("a")
			if got := l.nodes["a"].copy.LostRecords(); got != 0 {
				t.Errorf("31 days after the first marker the copy counts %d lost records, want 0", got)
			}
		})
	}
}

// A salvage cannot say which edits an unreadable record is about, only that they
// are older than the new site of the copy: its marker has a Through of zero. A
// program that asks for such an edit has the old site, and reads its rows again.
// One that asks for a new edit hears nothing, because the record is not about it.
func TestAMarkerFromASalvageIsAboutTheOldSite(t *testing.T) {
	for _, tt := range []struct {
		name    string
		through int64
		unnamed int
	}{
		{"from a salvage", 0, 0},
		{"found by a scrub after the edit", 1 << 20, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.write("a", 1, value(1))
			old := l.state("a")
			l.must(l.nodes["a"].store.Update(func(tx replica.Tx) error {
				return tx.MarkLost(replica.LostMarker{Sum: replica.Sum{1}, Table: "plays", Day: l.now / 86_400_000, Through: tt.through})
			}))
			l.boot("a")
			l.connectAll()
			l.deliver()
			if got := l.nodes["a"].copy.LostRecords(); got != 1 {
				t.Errorf("got %d lost records, want the marker", got)
			}

			l.nodes["a"].answers = nil
			l.take("a")(l.nodes["a"].copy.Wait(l.now, 1, old.Site, 0, old.Seq))
			from := l.state("a").Seq
			l.write("a", 2, value(2)) // the next one replaces it, so it is not in the table
			l.write("a", 2, value(3))
			l.wait("a", 2, from)
			l.deliver()
			got := l.nodes["a"].answers
			if len(got) != 2 || !errors.Is(got[0].Err, replica.ErrSiteChanged) || got[1].Err != nil || got[1].Unnamed != tt.unnamed {
				t.Errorf("got %+v, want ErrSiteChanged for the old edit and %d unnamed for the new one", got, tt.unnamed)
			}
		})
	}
}

// The record of an edit is damaged on one node, and a marker stands for it. A peer
// that still has the record sends it again. That is no second loss.
func TestARecordThatComesBackAfterItsMarkerIsNoNewLoss(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprint("restart ", restart), func(t *testing.T) {
			l := newLab(t, "a", "b", "c")
			l.write("a", 1, value(1))
			l.now++
			l.write("b", 1, value(2))
			l.wake("b")
			l.deliver()
			if got := l.lostRecords("a"); got != 1 {
				t.Fatalf("a has %d lost records, want 1", got)
			}
			l.cut("a", "b", "c")
			if flipped, err := l.nodes["a"].disk.FlipLost(0, 1); err != nil || !flipped {
				t.Fatalf("flipping a bit: %v, %v", flipped, err)
			}
			l.scrub("a")
			if restart {
				l.start("a")
			}
			l.nodes["a"].lost = 0
			l.connectAll()
			l.deliver()
			if got := l.lostRecords("a"); got != 1 {
				t.Errorf("a has %d lost records, want the one of its peer", got)
			}
			if got := l.nodes["a"].lost; got != 0 {
				t.Errorf("a counts %d new lost edits, want 0", got)
			}
		})
	}
}
