package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// putOlder does what a person does who copies an earlier file over the one of the copy.
// The inode stays, so only the numbers show that it is an older one. A program reads it at
// once. Without a program, the second read of the agent finds no healthy file, and the
// agent empties this one too.
func (m *machine) putOlder(older []byte) {
	name := filepath.Join(m.copyDir(), store.FileName)
	m.program.kill()
	if err := os.Remove(name + "-shm"); !errors.Is(err, os.ErrNotExist) {
		check(m.w.t, err)
	}
	check(m.w.t, os.WriteFile(name+"-wal", nil, 0o600))
	check(m.w.t, os.WriteFile(name, older, 0o600))
	m.program = m.open()
	equal(m.w.t, m.number("SELECT count(*) > 0 FROM plays"), 1)
	// The world of a test can have copied the directory. Another inode gives a new site too,
	// and would hide what the numbers have to show.
	check(m.w.t, m.exec("UPDATE liken_copy SET inode = ?", int64(inodeOf(m.copyDir()))))
}

// TestAnOlderFileWhileTheAgentEmpties has an agent that ended when it was about to empty a
// damaged file, and then an older healthy one in the place. The peers have edits of the
// old site that this file lacks. A new edit under one of their numbers would vanish.
func TestAnOlderFileWhileTheAgentEmpties(t *testing.T) {
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	b.set("row-050-x", 1)
	a.sees("row-050-x", 1)
	b.stop()
	check(t, b.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
	older, err := os.ReadFile(filepath.Join(b.copyDir(), store.FileName))
	check(t, err)
	b.start().use()
	b.set("late", 2)
	a.sees("late", 2)
	b.stop()
	site := b.saved().Site
	b.putOlder(older) // The disk lost the log with the last edit.
	b.breakOnlyTheIndex()
	b.changeSaved(func(f *facts) { f.Finding = finding{Text: "an index lacks a row", Table: "plays"} })
	b.mayEnd = true
	b.disk = newBadDisk(t, b.dir, diskFault{agentEnd, diskUse{"aside", "read", numbers.ReplaceAllString("state/scratch/"+databaseUID+"/database.sqlite-wal", "*")}, 1})
	b.start()
	eventually(t, "the agent ends", func() bool { _, _, dead := b.disk.state(); return dead })
	b.stop()
	b.disk.starts(t)
	equal(t, b.saved().Finding.Emptying, true)
	b.putOlder(older)

	w.net.split([]string{"b-keeper"}, []string{"a-keeper"}, true)
	b.start().use()
	eventually(t, "the copy is open", func() bool { return b.copyIs(true) })
	equal(t, b.state().Site != site, true)
	b.set("late", 3)
	// Two edits in one millisecond have no order in time, and then the site decides.
	written := b.number("SELECT liken_at FROM liken_sync_plays WHERE id = 'late'")
	eventually(t, "the next millisecond", func() bool { return time.Now().UnixMilli() > int64(written) })
	a.set("late", 9) // It replaces the 2, and nobody here knows of the 3.
	w.net.split([]string{"b-keeper"}, []string{"a-keeper"}, false)
	b.sees("late", 9)
	for _, m := range []*machine{a, b} {
		eventually(t, "liken_lost has the edit that lost", func() bool { return m.number("SELECT count(*) FROM liken_lost") == 1 })
	}
}

// TestASecondEndAfterARepair has an agent that ends when the file is new, and once more at
// each place where it saves something about that. The new file counts from zero, and must
// not look like an older one.
func TestASecondEndAfterARepair(t *testing.T) {
	t.Parallel()
	images := brokenCopies(t)
	first := diskFault{agentEnd, diskUse{"aside", "sync", numbers.ReplaceAllString("state/copies/"+databaseUID+"/database.sqlite", "*")}, 1}
	m, disk := repairWorld(t, images[0].dir, false, first)
	m.playsTheFaults(t)
	m.keepsTheEdits(t, nil, images[0].rows, false)
	m.stop()
	played := 0
	for _, second := range disk.everyFault() {
		if u := second.use; second.n == 0 || second.kind != agentEnd || u.step != "open" || u.op == "read" || !strings.HasPrefix(u.file, "state/saved") && !strings.HasPrefix(u.file, "run") {
			continue
		}
		played++
		t.Run(fmt.Sprint(second), func(t *testing.T) {
			t.Parallel()
			m, _ := repairWorld(t, images[0].dir, false, first, second)
			m.playsTheFaults(t)
			m.keepsTheEdits(t, nil, images[0].rows, false)
		})
	}
	equal(t, played > 5, true)
	// The facts must not name a site before the file on the disk has it.
	for n := range 3 {
		cut := diskFault{powerCut, diskUse{"emptied", "sync", "state/saved"}, n + 1}
		t.Run(fmt.Sprint(cut), func(t *testing.T) {
			t.Parallel()
			m, _ := repairWorld(t, images[1].dir, false, cut)
			m.playsTheFaults(t)
			m.keepsTheEdits(t, nil, images[1].rows, false)
		})
	}
}

// TestAnOlderFileDuringARepair lets the agent end at each place where a repair uses the
// disk. When it starts again, an older healthy file is in the place. Every number of the
// old site that a peer can have counted needs a new site, whatever the repair had done.
func TestAnOlderFileDuringARepair(t *testing.T) {
	images := brokenCopies(t)
	for i, damage := range damages {
		if damage.short {
			continue
		}
		t.Run(damage.name, func(t *testing.T) {
			m, disk := repairWorld(t, images[i].dir, false)
			site := m.saved().Site
			m.playsTheFaults(t)
			m.keepsTheEdits(t, nil, images[i].rows, damage.lacks)
			m.stop()
			places := countPlaces(t)
			for n, f := range disk.everyFault() {
				if f.kind != agentEnd || !playsNow(n, i) {
					continue
				}
				t.Run(fmt.Sprint(f), func(t *testing.T) {
					t.Parallel()
					m, disk := repairWorld(t, images[i].dir, false, f)
					// The other nodes have counted every edit.
					check(t, store.Recorded{Dir: m.path("run"), Name: databaseUID, BootID: m.boot}.Write(images[i].seq))
					m.program = m.open()
					m.start()
					ended := false
					eventually(t, "the agent ends, or the repair did", func() bool {
						_, _, ended = disk.state()
						return ended || m.repaired()
					})
					places(ended)
					if !ended {
						t.Skip("the agent did not come to this place")
					}
					m.stop()
					disk.starts(t)
					m.putOlder(images[i].older)
					m.start()
					eventually(t, "the copy is open", func() bool { return m.copyIs(true) })
					equal(t, m.state().Site != site, true)
					check(t, checkFile(t.Context(), m.copyDir(), "PRAGMA integrity_check"))
				})
			}
		})
	}
}
