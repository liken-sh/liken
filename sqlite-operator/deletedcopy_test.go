package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// aCopyToDelete has a node whose copy nobody mounts, and that two durable nodes can replace.
func aCopyToDelete(t *testing.T, node string, decide time.Duration, more ...string) (*world, *machine) {
	w := newWorld(t, append(more, node, "b-keeper", "c-keeper")...)
	w.pace.Decide = decide
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	a := w.nodes[node]
	a.hasCondition(sqlite.SafeToRemove, "True", "")
	return w, a
}

// TestAnObjectThatIsDeletedWhileTheNodeIsOff has a copy that must compare again
// before it knows that nothing is lost.
func TestAnObjectThatIsDeletedWhileTheNodeIsOff(t *testing.T) {
	t.Parallel()
	w, a := aCopyToDelete(t, "a", within)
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
		w, a := aCopyToDelete(t, "a", quick.Decide)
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
	w, a := aCopyToDelete(t, "a", quick.Decide)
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
	w, a := aCopyToDelete(t, "a", quick.Decide)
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

// waitsForAnswersOf looks for the names in the condition. A node that is there leaves it
// when it has compared again.
func (m *machine) waitsForAnswersOf(names ...string) {
	m.w.t.Helper()
	eventually(m.w.t, "SafeToRemove waits for "+strings.Join(names, ", "), func() bool {
		c := m.conditionOf(sqlite.SafeToRemove)
		return c.Status == conditions.False && c.Reason == waitingForAnswers && strings.HasSuffix(c.Message, "These have not: "+strings.Join(names, ", "))
	})
}

// TestAnObjectThatIsDeletedAfterAPowerCut has links that still look up. A program reaches
// only the copy that somebody wants to remove, so that one must not go. A copy that was
// durable a moment ago has forgotten what its peers confirmed, and they confirm it again
// at once when they have power.
func TestAnObjectThatIsDeletedAfterAPowerCut(t *testing.T) {
	t.Parallel()
	keepers := []string{"b-keeper", "c-keeper"}
	never := func(*world, *machine) {}
	noLonger := func(w *world, m *machine) {
		w.api.put("nodes", aNode(m.name, false))
		eventually(w.t, "the copy is not durable", func() bool { return !m.saved().Durable })
	}
	for _, tc := range []struct {
		name, node    string
		before, after func(*world, *machine)
		off           []string
	}{
		{"never durable, both off", "a", never, never, keepers},
		{"never durable, one off", "a", never, never, keepers[1:]},
		{"durable until the power cut", "a-keeper", never, noLonger, keepers},
		{"durable until before it", "a-keeper", noLonger, never, keepers},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, a := aCopyToDelete(t, tc.node, 3*time.Second)
			tc.before(w, a)
			a.hasCondition(sqlite.SafeToRemove, "True", "HeldElsewhere")
			back := w.net.powerCut(tc.off...)
			defer back()
			tc.after(w, a)
			name := w.api.copies(t)[a.name].Name
			w.api.remove("databasecopies", name)
			w.api.hasEvent(t, "DatabaseCopy", name, copyNotSafe)
			equal(t, len(a.keptFiles("removed")), 0)
			a.waitsForAnswersOf(tc.off...)
			equal(t, w.api.posted(copyRemoved), 0)

			back()
			a.goesAfterItCameBack(t)
		})
	}
}

// goesAfterItCameBack waits longer than the core of a copy waits for an answer, 30 seconds.
// The first message on the new links can come before the other node knows that the object
// is there again, and then it is lost.
func (m *machine) goesAfterItCameBack(t *testing.T) {
	t.Helper()
	began := time.Now()
	deleted := m.deletesWhatIsUnwanted(45 * time.Second)
	t.Logf("the copy went after %s and %d deletions", time.Since(began).Round(time.Millisecond), deleted)
	equal(t, m.api.posted(copyRemoved), 1)
}

// deletesWhatIsUnwanted plays the operator until the copy is gone or the time is over, and
// counts the objects that it deleted.
func (m *machine) deletesWhatIsUnwanted(long time.Duration) (deleted int) {
	for end := time.Now().Add(long); time.Now().Before(end) && m.api.posted(copyRemoved) == 0; time.Sleep(10 * time.Millisecond) {
		if c, there := m.api.copies(m.w.t)[m.name]; there && c.IsUnwanted() {
			m.api.remove("databasecopies", c.Name)
			deleted++
		}
	}
	return deleted
}

// TestAnObjectThatIsDeletedBesideACopyThatHangs has a durable copy that is linked and does
// not answer.
func TestAnObjectThatIsDeletedBesideACopyThatHangs(t *testing.T) {
	t.Parallel()
	hangs := func(t *testing.T, names ...string) (w *world, a *machine, release func()) {
		w, a = aCopyToDelete(t, "a", 300*time.Millisecond, names...)
		release = w.nodes["c-keeper"].holds()
		w.api.remove("databasecopies", w.api.copies(t)["a"].Name)
		return w, a, release
	}
	t.Run("enough others answer", func(t *testing.T) {
		t.Parallel()
		w, a, _ := hangs(t, "d-keeper")
		w.api.hasEvent(t, "Database", "progress", copyRemoved)
		equal(t, w.api.posted(copyNotSafe), 0)
		eventually(t, "the files are in kept", func() bool { return len(a.keptFiles("removed")) == 1 })
	})
	t.Run("too few others answer", func(t *testing.T) {
		t.Parallel()
		w, a, release := hangs(t)
		w.api.hasEvent(t, "DatabaseCopy", sqlite.CopyName("progress", "a"), copyNotSafe)
		a.waitsForAnswersOf("c-keeper")
		equal(t, a.deletesWhatIsUnwanted(3*time.Second), 0)
		a.waitsForAnswersOf("c-keeper")

		release()
		a.goesAfterItCameBack(t)
	})
}

// TestAnObjectThatIsDeletedAMomentTooEarly has a copy that cannot go when it asks, and can
// before the time is over, as beside programs that write.
func TestAnObjectThatIsDeletedAMomentTooEarly(t *testing.T) {
	t.Parallel()
	w, a := aCopyToDelete(t, "a", 2*time.Second)
	kept := filepath.Join(state(a.path("state")).kept(), "1700000000."+databaseUID+"."+unreadFile)
	check(t, os.Mkdir(kept, 0o700))
	w.api.remove("databasecopies", w.api.copies(t)["a"].Name)
	time.Sleep(500 * time.Millisecond)
	equal(t, w.api.posted(copyRemoved), 0)
	check(t, os.Remove(kept))
	w.api.hasEvent(t, "Database", "progress", copyRemoved)
	equal(t, w.api.posted(copyNotSafe), 0)
}

// TestAnObjectThatIsDeletedAfterTheAnswers has a file on the node that holds the copy up.
// The others answer, and lose their power before the copy can go.
func TestAnObjectThatIsDeletedAfterTheAnswers(t *testing.T) {
	t.Parallel()
	w, a := aCopyToDelete(t, "a", 10*time.Second)
	kept := filepath.Join(state(a.path("state")).kept(), "1700000000."+databaseUID+"."+unreadFile)
	check(t, os.Mkdir(kept, 0o700))
	w.api.remove("databasecopies", w.api.copies(t)["a"].Name)
	eventually(t, "both have answered", func() bool {
		answered := make(chan bool)
		a.ask(func(l *live) error {
			got, err := l.removalAnswers()
			answered <- l.removalAsked > 0 && len(got.waits) == 0
			return err
		})
		return <-answered
	})
	defer w.net.powerCut("b-keeper", "c-keeper")()
	time.Sleep(answersFresh + 500*time.Millisecond)
	check(t, os.Remove(kept))
	w.api.hasEvent(t, "DatabaseCopy", sqlite.CopyName("progress", "a"), copyNotSafe)
	equal(t, w.api.posted(copyRemoved), 0)
	equal(t, len(a.keptFiles("removed")), 0)
}

// TestAnObjectThatIsDeletedWithoutTheSchema has a copy that refuses the accepted schema, so
// rows of the others wait for it. They still have everything of the copy.
func TestAnObjectThatIsDeletedWithoutTheSchema(t *testing.T) {
	t.Parallel()
	w, a := aCopyToDelete(t, "a", within)
	// The copy waits until the agent knows the schema, because each look at the present one
	// ends a refusal.
	waits, refuse := make(chan struct{}), make(chan struct{})
	refuses := sync.OnceFunc(func() { close(refuse) })
	defer refuses()
	a.ask(func(l *live) error { close(waits); <-refuse; l.refused = nextSchema; return nil })
	<-waits
	w.api.put("databases", aDatabase(nextSchema))
	agent := a.agent.Load()
	eventually(t, "the agent of a knows the schema", func() bool {
		agent.mu.Lock()
		defer agent.mu.Unlock()
		return agent.databases[mustUID(databaseUID)].facts.Schema == nextSchema
	})
	refuses()
	b, c := w.nodes["b-keeper"], w.nodes["c-keeper"]
	eventually(t, "b has the schema", func() bool { return b.exec("INSERT INTO plays(id, note) VALUES ('new', 'x')") == nil })
	eventually(t, "c has the row", func() bool { return c.number("SELECT count(note) FROM plays WHERE id = 'new'") == 1 })
	eventually(t, "the row waits on a", func() bool {
		unknown := make(chan int)
		a.ask(func(l *live) error { unknown <- l.copy.Unknown(); return nil })
		return <-unknown > 0
	})
	a.hasCondition(sqlite.SafeToRemove, "True", "")
	w.api.remove("databasecopies", w.api.copies(t)["a"].Name)
	w.api.hasEvent(t, "Database", "progress", copyRemoved)
	equal(t, w.api.posted(copyNotSafe), 0)
}

// TestAnObjectThatIsDeletedWithAllNodesUp takes no longer than the comparison. The count
// for the conditions has pauses, and the answer does not wait for them.
func TestAnObjectThatIsDeletedWithAllNodesUp(t *testing.T) {
	t.Parallel()
	w, a := aCopyToDelete(t, "a", time.Hour)
	counted := make(chan struct{})
	a.ask(func(l *live) error { l.measureAt = time.Now().Add(time.Hour); close(counted); return nil })
	<-counted
	began := time.Now()
	w.api.remove("databasecopies", w.api.copies(t)["a"].Name)
	w.api.hasEvent(t, "Database", "progress", copyRemoved)
	t.Logf("the copy was gone after %s", time.Since(began))
	equal(t, w.api.posted(copyNotSafe), 0)
}
