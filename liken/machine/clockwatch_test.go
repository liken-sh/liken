package machine

import (
	"os"
	"path/filepath"
	"testing"
)

func watchClockFacts(t *testing.T) (FactsTree, *TreeWatch) {
	t.Helper()
	tree := FactsTree{Dir: t.TempDir()}
	if err := tree.WriteTime(TimeStatus{State: TimeFreeRunning}); err != nil {
		t.Fatal(err)
	}
	w, err := WatchFactsTree(t.Context(), tree.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return tree, w
}

func TestAClockWriteOnlyWakesTheClockReader(t *testing.T) {
	tree, w := watchClockFacts(t)
	if err := tree.WriteTime(TimeStatus{State: TimeUnsynchronized}); err != nil {
		t.Fatal(err)
	}
	awaitWake(t, w.Clock)
	expectCloseWithoutWake(t, tree.Dir, w.Wake)
}

func TestAClockWriteCannotHideAnotherFact(t *testing.T) {
	tree, w := watchClockFacts(t)
	if err := tree.WriteTime(TimeStatus{State: TimeUnsynchronized}); err != nil {
		t.Fatal(err)
	}
	writeClose(t, tree.Dir, "role")
	awaitWake(t, w.Wake)
	awaitWake(t, w.Clock)
}

func TestReplacingTheClockDirectoryNeedsAFullRead(t *testing.T) {
	tree, w := watchClockFacts(t)
	if err := os.Rename(filepath.Join(tree.Dir, "time"), filepath.Join(tree.Dir, "old")); err != nil {
		t.Fatal(err)
	}
	awaitWake(t, w.Wake)
	if err := tree.WriteTime(TimeStatus{State: TimeUnsynchronized}); err != nil {
		t.Fatal(err)
	}
	if err := w.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := tree.WriteTime(TimeStatus{State: TimeSynchronized}); err != nil {
		t.Fatal(err)
	}
	awaitWake(t, w.Clock)
}
