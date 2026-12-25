package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// TestADamagedFileWithoutItsLog has the last edits only in the log. Nothing in the files
// shows that a log was there, but /run has the number that the copy had reached. After a
// reboot, the disk has it.
func TestADamagedFileWithoutItsLog(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		gone bool
		page string // the table whose page is damaged too
		boot string
		want string
		back int
	}{
		{"with its log", false, "", "boot-1", salvagedFile, 0},
		{"without its log", true, "", "boot-1", incompleteFile, 1},
		{"with its log, after a reboot", false, "", "boot-2", salvagedFile, 0},
		{"without its log, after a reboot", true, "", "boot-2", incompleteFile, 1},
		{"with its log, and nobody can read its number", false, "liken_state", "boot-1", incompleteFile, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "a-keeper", "b-keeper")
			w.nodes["a-keeper"].start().use()
			b := w.nodes["b-keeper"]
			b.start().use()
			b.set("row-050-x", 1)
			w.nodes["a-keeper"].sees("row-050-x", 1)
			b.stop()
			check(t, b.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
			name := filepath.Join(b.copyDir(), store.FileName)
			before, err := os.ReadFile(name)
			check(t, err)
			b.start().use()
			b.set("late", 2)
			w.nodes["a-keeper"].sees("late", 2) // So the number is in /run.
			b.stop()
			b.boot = tc.boot
			if tc.gone {
				b.program.kill()
				check(t, os.Remove(name+"-wal"))
				check(t, os.WriteFile(name, before, 0o600))
				b.program = b.open()
			}
			check(t, b.exec("PRAGMA wal_checkpoint(TRUNCATE)")) // A page in the log would hide the damage.
			b.breakOnlyTheIndex()                               // Every row comes back from such a file.
			if tc.page != "" {
				b.breakRoot(tc.page)
			}
			b.changeSaved(func(f *facts) { f.Finding = finding{Text: "an index lacks a row", Table: "plays"} })
			b.start()
			eventually(t, "the repair ended", func() bool { return len(b.keptFiles(salvagedFile, incompleteFile)) == 1 })
			equal(t, len(b.keptFiles(tc.want)), 1)
			eventually(t, "the Event about the older file", func() bool { return w.api.posted("WentBack") == tc.back })
			b.use().sees("late", 2)
			b.stop()
			seq := b.number("SELECT seq FROM liken_state")
			equal(t, b.saved().Reached[presentFile] <= int64(seq), true) // The new file counts from zero.
		})
	}
}

// TestAnOlderFileAfterAReboot has a snapshot in the place of the file, or no file. It
// tells that once, because the number of the older file counts from then on.
func TestAnOlderFileAfterAReboot(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		lose func(b *machine, before []byte)
	}{
		{"an older file", func(b *machine, before []byte) {
			name := filepath.Join(b.copyDir(), store.FileName)
			check(b.w.t, os.Remove(name+"-wal"))
			check(b.w.t, os.WriteFile(name, before, 0o600))
		}},
		{"no file", func(b *machine, _ []byte) { b.wipe() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "a-keeper", "b-keeper")
			a, b := w.nodes["a-keeper"].start().use(), w.nodes["b-keeper"]
			b.start().use()
			b.set("early", 1)
			a.sees("early", 1)
			b.stop()
			check(t, b.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
			before, err := os.ReadFile(filepath.Join(b.copyDir(), store.FileName))
			check(t, err)
			b.start().use()
			for n := range 20 {
				b.set("late", n)
			}
			a.sees("late", 19)
			b.stop()
			b.program.kill()
			tc.lose(b, before)
			for _, boot := range []string{"boot-2", "boot-3"} {
				b.boot = boot
				check(t, os.RemoveAll(b.path("run")))
				check(t, os.MkdirAll(b.path("run"), 0o700))
				b.start().use().sees("late", 19)
				b.stop()
				equal(t, w.api.posted("WentBack"), 1)
			}
		})
	}
}

// TestACopyThatNoticesItsOldFile has no peer that told it.
func TestACopyThatNoticesItsOldFile(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "b-keeper")
	b := w.nodes["b-keeper"]
	b.start().use()
	b.ask(func(l *live) error { return l.alert(replica.Alert{Kind: replica.AlertWentBack}) })
	eventually(t, "the Event names no node", func() bool {
		return slices.ContainsFunc(w.api.events.List(), func(e events.Event) bool {
			return e.Reason == "WentBack" && strings.HasPrefix(e.Message, "The copy lacks a row that it had")
		})
	})
}

// TestTheNumberThatAPowerCutLeaves has no end of the agent that would save it.
func TestTheNumberThatAPowerCutLeaves(t *testing.T) {
	a := &nodeAgent{state: newState(t), space: plenty(), cfg: agentConfig{RunDir: t.TempDir(), Pace: quick}, databases: map[uid]*database{}}
	d := newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}})
	l := &live{d: d}
	onDisk := func() int64 { f, _ := a.state.read(d.uid); return f.Reached[presentFile] }
	l.noteReached(40)
	l.saveHeld(time.Now())
	equal(t, onDisk(), 0) // Not each edit costs one more write.
	l.saveHeld(time.Now().Add(heldQuiet))
	equal(t, onDisk(), 40)
	l.noteReached(50)
	l.heldSince = time.Now().Add(-heldLongest)
	l.noteReached(60)
	l.saveHeld(time.Now())
	equal(t, onDisk(), 60) // But a program cannot put it off for ever.
	d.restartReached(3)
	equal(t, onDisk(), 3)
}

// TestARepairThatFailsOnce has a damaged file, and a repair that ends early or fails, so
// the next try sets the file aside again. What the agent says must not depend on that.
func TestARepairThatFailsOnce(t *testing.T) {
	t.Parallel()
	at := func(op, name string) *diskFault {
		return &diskFault{onError, diskUse{"aside", op, numbers.ReplaceAllString(name, "*")}, 1}
	}
	for _, tc := range []struct {
		name  string
		crash string
		fault *diskFault
	}{
		{"it cannot read the new copy", "", at("read", "state/scratch/"+databaseUID+"/database.sqlite-wal")},
		{"it cannot sync the database", "", at("sync", "state/copies/"+databaseUID+"/database.sqlite")},
		{"the agent ends after it kept the file", "aside", nil},
		{"the agent ends after it emptied the file", "emptied", nil},
	} {
		for _, gone := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, without the log %t", tc.name, gone), func(t *testing.T) {
				t.Parallel()
				w := newWorld(t, "b")
				b := w.nodes["b"]
				b.start().use()
				b.set("row-050-x", 1)
				b.stop()
				check(t, b.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
				b.breakOnlyTheIndex()
				lose := func(string) error { return nil }
				if gone {
					b.fillLog()
					lose = os.Remove
				}
				b.loseLog(lose)
				b.changeSaved(func(f *facts) { f.Finding = finding{Text: "an index lacks a row", Table: "plays"} })
				b.crash, b.mayEnd = tc.crash, true
				if tc.fault != nil {
					b.disk = newBadDisk(t, b.dir, *tc.fault)
				}
				b.start()
				if tc.crash != "" {
					eventually(t, "the agent ends", b.died.Load)
					b.stop()
					b.crash = ""
					b.start()
				}
				eventually(t, "the repair ended", b.repaired)
				if tc.fault != nil {
					equal(t, b.disk.provesNothing(), "")
				}
				b.stop() // Every Event is there.
				equal(t, len(b.keptFiles(incompleteFile)) > 0, gone)
				equal(t, w.api.posted("WentBack") > 0, gone)
			})
		}
	}
}
