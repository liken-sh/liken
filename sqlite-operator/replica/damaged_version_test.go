package replica_test

import (
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/replica/simulate"
)

func (l *lab) version(name string, id int64) (v replica.Version) {
	l.t.Helper()
	l.must(l.nodes[name].store.View(func(tx replica.Tx) error {
		ch, _, err := tx.Row(play(id))
		v = ch.Version
		return err
	}))
	return v
}

// The only other node that had the edit lost its disk, and the edit was damaged
// on the disk of its writer. An older version that is whole is better than the
// damaged contents.
func TestAWholeVersionReplacesADamagedOneThatNobodyHas(t *testing.T) {
	l := newLab(t, "a", "b", "c")
	l.write("a", 1, value(1))
	l.wake("a")
	l.deliver()
	for _, link := range [][2]string{{"a", "b"}, {"b", "a"}, {"a", "c"}, {"c", "a"}} {
		l.take(link[0])(l.nodes[link[0]].copy.Disconnected(l.now, link[1]))
	}
	l.write("b", 1, value(2))
	l.wake("b")
	l.deliver()
	l.tick(1_000)
	l.deliver()
	l.want(1, 2, "b", "c")
	l.nodes["c"] = &node{disk: newDisk(t)}
	l.must(l.nodes["c"].disk.Migrate(len(simulate.Schemas) - 1))
	l.start("c")
	if flipped, err := l.nodes["b"].disk.Flip(play(1), simulate.Contents, 0); err != nil || !flipped {
		t.Fatalf("flipping a bit: %v, %v", flipped, err)
	}
	l.connectAll()
	for range 3 {
		l.deliver()
		l.tick(40_000)
		l.deliver()
		l.scrub("b")
	}
	l.want(1, 1, "a", "b", "c")
	for _, name := range l.names {
		if got := l.lostRecords(name); got != 1 {
			t.Errorf("%s has %d lost records, want the one of the damaged contents", name, got)
		}
	}
}

// A time under zero is the one of a doubtful version, so an edit never has it.
func TestAnEditFromBefore1970IsNoDoubtfulVersion(t *testing.T) {
	l := newLab(t, "a", "b")
	if changed, err := l.nodes["a"].disk.Edit(-5, play(1), false, []replica.Column{{Name: "position", Value: value(7)}}); err != nil || !changed {
		t.Fatalf("writing a row: %v, %v", changed, err)
	}
	for range 3 {
		l.wake("a")
		l.deliver()
		l.tick(40_000)
		l.deliver()
	}
	l.want(1, 7, "a", "b")
	if got := l.version("b", 1); got.Doubtful() || len(l.nodes["a"].copy.Doubtful()) != 0 {
		t.Errorf("b has the version %v and a says %v, want an edit", got.Stamp, l.nodes["a"].copy.Doubtful())
	}
}

// The file went back in time, so the counter is behind the edit in the row. The
// new version still has to say that its writer saw the old edit.
func TestAnEditAfterTheFileWentBackClaimsTheNewerEdit(t *testing.T) {
	old := replica.Version{Stamp: replica.Stamp{At: 1, Site: 5, N: 9}, From: 3}
	v := replica.Next(&old, 2, 5, 4, false, nil)
	if !v.Possible() || !v.Saw(old.Stamp) {
		t.Errorf("got %+v, which is not possible or did not see %v", v, old.Stamp)
	}
}
