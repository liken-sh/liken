package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// aCopyToDelete has a node that is not durable, and whose copy nobody mounts.
func aCopyToDelete(t *testing.T, decide time.Duration) (*world, *machine) {
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	w.pace.Decide = decide
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	a := w.nodes["a"]
	a.hasCondition(sqlite.SafeToRemove, "True", "")
	return w, a
}

// TestAnObjectThatIsDeletedWhileTheNodeIsOff has a copy that must compare again
// before it knows that nothing is lost.
func TestAnObjectThatIsDeletedWhileTheNodeIsOff(t *testing.T) {
	t.Parallel()
	w, a := aCopyToDelete(t, within)
	a.stop()
	w.api.remove("databasecopies", w.api.copies(t)["a"].Name)
	a.start()
	w.api.hasEvent(t, "Database", "progress", copyRemoved)
	equal(t, w.api.posted(copyNotSafe), 0)
	eventually(t, "the files are in kept", func() bool { return len(a.keptFiles("removed")) == 1 })
	_, exists := w.api.copies(t)["a"]
	equal(t, exists, false)
}

// TestADeletedObjectComesBackWhenNobodyAnswers has a copy with the only edits.
func TestADeletedObjectComesBackWhenNobodyAnswers(t *testing.T) {
	t.Parallel()
	keepers := []string{"b-keeper", "c-keeper"}
	cutOff := func(t *testing.T) (*world, *machine) {
		w, a := aCopyToDelete(t, quick.Decide)
		w.net.split([]string{"a"}, keepers, true)
		a.set("only-on-a", 1)
		a.stop()
		w.api.remove("databasecopies", w.api.copies(t)["a"].Name)
		a.start()
		w.api.hasEvent(t, "DatabaseCopy", sqlite.CopyName("progress", "a"), copyNotSafe)
		a.hasCondition(sqlite.SafeToRemove, "False", "")
		return w, a
	}
	t.Run("it goes when the edits are elsewhere", func(t *testing.T) {
		w, a := cutOff(t)
		w.net.split([]string{"a"}, keepers, false)
		a.hasCondition(sqlite.SafeToRemove, "True", sqlite.DeletedBefore)
		w.api.remove("databasecopies", w.api.copies(t)["a"].Name) // as the operator does
		w.api.hasEvent(t, "Database", "progress", copyRemoved)
		w.nodes["b-keeper"].sees("only-on-a", 1)
	})
	t.Run("a restart does not forget it", func(t *testing.T) {
		w, a := cutOff(t)
		eventually(t, "the agent saved it", func() bool { return a.saved().Unwanted })
		a.stop()
		w.net.split([]string{"a"}, keepers, false)
		a.start()
		a.hasCondition(sqlite.SafeToRemove, "True", sqlite.DeletedBefore)
	})
	t.Run("a pod used it since", func(t *testing.T) {
		w, a := cutOff(t)
		check(t, a.mount(0))
		w.net.split([]string{"a"}, keepers, false)
		eventually(t, "a says safe", a.saysSafe)
		c, _ := conditions.Find(w.api.copies(t)["a"].Status.Conditions, sqlite.SafeToRemove)
		equal(t, c.Reason != sqlite.DeletedBefore, true)
		equal(t, a.saved().Unwanted, false)
	})
}

// TestTheFilesOfACopyAreGone has a person who erased copies/ and nothing else.
func TestTheFilesOfACopyAreGone(t *testing.T) {
	t.Parallel()
	w, a := aCopyToDelete(t, quick.Decide)
	a.notify().durable(a.set("one", 1))
	a.stop()
	check(t, os.Rename(a.copyDir(), a.path("erased")))
	a.start().use()
	a.sees("one", 1)
	w.api.hasEvent(t, "DatabaseCopy", sqlite.CopyName("progress", "a"), "WentBack")
	for _, e := range w.api.events.About("DatabaseCopy", sqlite.CopyName("progress", "a")) {
		if e.Reason == "WentBack" {
			equal(t, strings.HasPrefix(e.Message, "The files of the copy are gone. The copy fills from the other nodes"), true)
		}
	}
}

// TestAnObjectThatIsDeletedWhileTheCopyIsClosed asks a copy whether it can go, and then
// its file is damaged and its disk full, so it does not answer.
func TestAnObjectThatIsDeletedWhileTheCopyIsClosed(t *testing.T) {
	t.Parallel()
	w, a := aCopyToDelete(t, quick.Decide)
	a.stop()
	a.breakHeader()
	a.reserve = 1 // More would be enough for this small file.
	a.free = func(string) (int64, error) { return 0, nil }
	a.start()
	a.hasCondition(sqlite.Damaged, "True", sqlite.DamagedFileNotKept)
	n := a.agent.Load()
	n.mu.Lock()
	n.databases[mustUID(databaseUID)].leaving = true
	n.mu.Unlock()
	w.api.remove("databasecopies", w.api.copies(t)["a"].Name)
	a.hasCondition(sqlite.Damaged, "True", sqlite.DamagedFileNotKept)
	w.api.hasEvent(t, "DatabaseCopy", sqlite.CopyName("progress", "a"), copyNotSafe)
}
