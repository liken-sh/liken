package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// TestTheEditsAfterADamagedPlaceOfTheLog has a copy with no other node, so only its own
// file can give them back.
func TestTheEditsAfterADamagedPlaceOfTheLog(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	a.set("before", 1)
	a.fillLog()
	// Without a checksum and without a number, nobody can tell that a commit was finished.
	eventually(t, "every edit has its checksum", func() bool { return a.number("SELECT count(*) FROM liken_sync_plays WHERE liken_sealed = 0") == 0 })
	a.program.kill()
	a.stop()
	a.breakLog("in-the-log-30")
	a.start().use()
	// One of the 41 rows is in the damaged place.
	eventually(t, "the others are back", func() bool { return a.number("SELECT count(*) FROM plays") >= 40 })
	w.api.hasEvent(t, "DatabaseCopy", "progress-a-keeper", "LogDamaged")
	for _, e := range w.api.events.About("DatabaseCopy", "progress-a-keeper") {
		// No count has the row of the damaged place.
		if e.Reason == "LogDamaged" && !strings.Contains(e.Message, "can be missing") {
			t.Errorf("the Event says nothing of the lost row: %s", e.Message)
		}
	}
}

// TestTheEditsWithoutAChecksumAfterADamagedPlace has a program that wrote while the agent was
// away. Nothing shows then that the commits after the damaged place were finished.
func TestTheEditsWithoutAChecksumAfterADamagedPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	a.set("before", 1)
	a.stop()
	a.fillLog()
	a.program.kill()
	a.breakLog("in-the-log-30")
	a.start().use()
	w.api.hasEvent(t, "DatabaseCopy", "progress-a-keeper", "LogDamaged")
	a.hasCondition(sqlite.SafeToRemove, "False", incompleteFile)
	equal(t, a.number("SELECT count(*) FROM plays WHERE id LIKE 'in-the-log-%'"), 30)
}

// TestAFileThatLackedEditsIsNotWhole has a log whose last edits come back from behind the
// damaged place. The copy then has the highest number again, but not all edits below it.
// Without a recorded number, only the damage says that edits can be missing.
func TestAFileThatLackedEditsIsNotWhole(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		forget func(a *machine)
	}{
		{"the number says it", func(*machine) {}},
		{"only the damage says it", func(a *machine) {
			check(a.w.t, os.RemoveAll(a.path("run")))
			check(a.w.t, os.MkdirAll(a.path("run"), 0o700))
			a.changeSaved(func(f *facts) { delete(f.Reached, presentFile) })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "a-keeper", "b-keeper")
			a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
			for _, m := range w.nodes {
				m.start().use()
			}
			for _, m := range w.nodes {
				m.becomesWhole()
			}
			a.fillLog()
			a.set("last", 1)
			b.sees("last", 1)
			for _, m := range w.nodes {
				m.program.kill()
				m.stop()
			}
			a.breakLog("in-the-log-30")
			tc.forget(a)
			a.start().use()
			w.api.hasEvent(t, "DatabaseCopy", "progress-a-keeper", "LogDamaged")
			a.ask(func(l *live) error { // The other node is away, so the copy cannot be whole again.
				f := l.d.current()
				equal(t, f.Filled || f.Whole, false)
				return nil
			})
			b.start().use()
			eventually(t, "the other node gives back the row", func() bool { return a.number("SELECT count(*) FROM plays") == 41 })
			equal(t, w.api.posted("WentBack"), 0) // The damage explains what the file lacked.
		})
	}
}

// TestTheFindingOfALogOutlivesAnEnd ends the agent after it saved what the store found and
// before it says so to the store. The rows are back then, so only the log still has the finding.
func TestTheFindingOfALogOutlivesAnEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	a.fillLog()
	a.set("last", 1)
	b.sees("last", 1)
	for _, m := range w.nodes {
		m.program.kill()
		m.stop()
	}
	a.breakLog("in-the-log-30")
	a.crash = "opened"
	a.start()
	eventually(t, "ends", func() bool { return a.died.Load() })
	a.stop()
	logs, err := state(a.path("state")).laterLogs(mustUID(databaseUID))
	check(t, err)
	equal(t, len(logs), 1)
	told := w.api.posted("LogDamaged")
	a.crash = ""
	a.start().use()
	eventually(t, "says it again", func() bool { return w.api.posted("LogDamaged") > told })
	logs, err = state(a.path("state")).laterLogs(mustUID(databaseUID))
	check(t, err)
	equal(t, len(logs), 0)
	b.start().use()
	eventually(t, "the other node gives back the row", func() bool { return a.number("SELECT count(*) FROM plays") == 41 })
}

// TestALogWhoseEditsAreNotAllBack has what the store says about such a log.
func TestALogWhoseEditsAreNotAllBack(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		found store.Regained
		says  string
		event string
	}{
		{"damage", store.Regained{Rows: 3, LeftOut: 2}, ".incomplete", "LogDamaged"},
		{"an unfinished read", store.Regained{Rows: 3, LeftOut: 2, Unfinished: true}, laterLog, "LogDamaged"},
		{"a power cut", store.Regained{LeftOut: 2, PowerCut: true}, "", "EditsOfAPowerCut"},
		{"a program that ended", store.Regained{LeftOut: 2, NotShown: 1, PowerCut: true}, "", "EditsPossiblyLost"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "a", "b-keeper", "c-keeper")
			a := w.nodes["a"]
			for _, m := range w.nodes {
				m.start().use()
			}
			a.hasCondition(sqlite.SafeToRemove, "True", "")
			log := filepath.Join(a.copyDir(), laterLog+"1")
			if !tc.found.PowerCut { // The store removes the log of a power cut.
				check(t, os.WriteFile(log, []byte("frames"), 0o600))
				tc.found.Kept = []string{log}
			}
			a.ask(func(l *live) error { return l.d.regained(&tc.found) })
			w.api.hasEvent(t, "DatabaseCopy", "progress-a", tc.event)
			if tc.found.PowerCut {
				a.hasCondition(sqlite.SafeToRemove, "True", "")
				return
			}
			a.hasCondition(sqlite.SafeToRemove, "False", tc.says)
		})
	}
}

// TestALogOnItsWayToKept ends after the first of the two steps.
func TestALogOnItsWayToKept(t *testing.T) {
	s, u := newState(t), mustUID(databaseUID)
	check(t, os.MkdirAll(s.copyDir(u), 0o700))
	log := filepath.Join(s.copyDir(u), laterLog+"1")
	check(t, os.WriteFile(log, []byte("frames"), 0o600))
	empty := filepath.Join(s.kept(), "1800000000."+databaseUID+".incomplete")
	check(t, os.Mkdir(empty, 0o700))
	dir, err := s.keepLog(log, u, time.Unix(1_800_000_001, 0))
	check(t, err)
	equal(t, dir, empty)
	data, err := os.ReadFile(filepath.Join(dir, store.FileName+"-wal"))
	check(t, err)
	equal(t, string(data), "frames")
	needed, err := s.needed(u)
	check(t, err)
	equal(t, needed, []string{empty})
}
