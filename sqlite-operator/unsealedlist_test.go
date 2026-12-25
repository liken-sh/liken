package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

func TestTheListOfChecksums(t *testing.T) {
	s, u := newState(t), mustUID(databaseUID)
	want := []replica.Unsealed{{Site: 4711, Seq: 9, Sum: replica.Sum{1, 2, 3}}, {Site: 4711, Seq: 10, Sum: replica.Sum{4}}}
	load := func() []replica.Unsealed {
		t.Helper()
		got, err := s.loadUnsealed(u)
		check(t, err)
		return got
	}
	equal(t, len(load()), 0) // a new copy
	check(t, s.saveUnsealed(u, want))
	equal(t, load(), want)
	marker := []replica.Unsealed{{Site: want[0].Site, Seq: want[0].Seq}} // The core knows by it that no list was lost.
	check(t, s.saveUnsealed(u, marker))
	equal(t, load(), marker)
	check(t, s.saveUnsealed(u, want))
	whole, err := os.ReadFile(s.unsealedFile(u))
	check(t, err)
	check(t, s.saveUnsealed(u, nil))
	equal(t, len(load()), 0)
	for name, data := range map[string][]byte{
		"nothing":        {},
		"a half":         whole[:len(whole)/2],
		"another number": bytes.Replace(whole, []byte("4711"), []byte("4712"), 1),
		"zeros":          make([]byte, len(whole)),
	} {
		t.Run(name, func(t *testing.T) {
			check(t, os.WriteFile(s.unsealedFile(u), data, 0o600))
			_, err := s.loadUnsealed(u)
			equal(t, errors.Is(err, errUnsealedLost), true)
		})
	}
	check(t, os.Remove(s.unsealedFile(u)))
	check(t, os.Mkdir(s.unsealedFile(u), 0o700)) // a file that cannot be read
	_, err = s.loadUnsealed(u)
	equal(t, err != nil && !errors.Is(err, errUnsealedLost), true)
}

// setAndHold makes an edit, and keeps the write lock right after it.
func (m *machine) setAndHold(t *testing.T, id string, position int) {
	t.Helper()
	check(t, m.exec("INSERT INTO plays(id, position) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET position = excluded.position; BEGIN IMMEDIATE", id, position))
}

// listedChecksums is how many edits left without a checksum in the store. The entry with no
// Sum is of no edit: it says up to where the store has them all.
func (m *machine) listedChecksums(t *testing.T) (n int) {
	t.Helper()
	list, err := state(m.path("state")).loadUnsealed(mustUID(databaseUID))
	check(t, err)
	for _, l := range list {
		if l.Sum != (replica.Sum{}) {
			n++
		}
	}
	return n
}

// TestAnEditThatLeavesWithoutItsChecksum has a program that writes all the time, so the
// agent cannot store the checksum of an edit before the edit leaves. Then the machine loses
// its power, and the disk damages the row.
func TestAnEditThatLeavesWithoutItsChecksum(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		lose bool // the list too
		says string
	}{
		{"the other nodes give the row back", false, "DamagedRowsFound"},
		{"nobody can check it", true, "UncheckedRows"},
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
			n := 0
			eventually(t, "an edit leaves without its checksum", func() bool {
				n++
				a.setAndHold(t, "hot", n)
				b.sees("hot", n) // The lock of the program holds up no edit.
				listed := a.listedChecksums(t)
				if listed == 0 { // The agent was between the commit and the lock.
					check(t, a.exec("COMMIT"))
				}
				return listed > 0
			})

			a.stop()
			a.program.kill()
			check(t, a.withoutTriggers("UPDATE plays SET position = -8 WHERE id = 'hot'")) // as damage in the page does
			check(t, os.RemoveAll(a.path("run")))
			a.boot = "boot-2"
			if tc.lose {
				check(t, os.WriteFile(state(a.path("state")).unsealedFile(mustUID(databaseUID)), []byte("{}"), 0o600))
			}
			a.start().use()
			w.api.hasEvent(t, "DatabaseCopy", w.api.copies(t)[a.name].Name, tc.says)
			// Without the list, two contents have one stamp, and any of them can stay.
			eventually(t, "the nodes agree", func() bool {
				at := a.position("hot")
				return at == b.position("hot") && (at == n || tc.lose && at == -8)
			})
		})
	}
}

func TestABackupAsksForEveryChecksum(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	client := notify.New(filepath.Join(a.copyDir(), notifySocket))
	for n := range 20 {
		a.set("last", n)
	}
	sealed := func() bool {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		whole, err := client.Seal(ctx)
		check(t, err)
		return whole
	}
	equal(t, sealed(), true)
	equal(t, a.number("SELECT seq - sealed_through FROM liken_state"), 0)
	a.setAndHold(t, "last", 21)
	equal(t, sealed(), false)
	check(t, a.exec("COMMIT"))
	equal(t, sealed(), true)
}

// holdsUntil makes edits, each with the write lock kept after it, until one leaves without
// its checksum. It returns with that lock, and with the position of the edit.
func (m *machine) holdsUntil(t *testing.T, id string, unsealed func() bool) (position int) {
	t.Helper()
	eventually(t, "an edit leaves without its checksum", func() bool {
		position++
		m.setAndHold(t, id, position)
		for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) {
			if unsealed() {
				return true
			}
		}
		check(t, m.exec("COMMIT")) // The agent was between the commit and the lock.
		return false
	})
	return position
}

// TestTheListIsOnTheDiskBeforeTheEditLeaves has a disk that refuses a step. Then the disk
// takes everything again, or the agent ends there and starts again.
func TestTheListIsOnTheDiskBeforeTheEditLeaves(t *testing.T) {
	t.Parallel()
	const list = databaseUID + ".unsealed"
	for _, tc := range []struct{ name, op, file string }{
		{"the list is not written", "write", list + ".new"},
		{"the list is not synced", "sync", list + ".new"},
		{"the list has not its name yet", "rename", list},
		{"the name is not synced", "sync", "saved"},
		{"the list is there, and the edit is not synced", "sync", store.FileName + "-wal"},
	} {
		for _, ends := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, and the agent ends %t", tc.name, ends), func(t *testing.T) {
				t.Parallel()
				w := newWorld(t, "a-keeper", "b-keeper")
				a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
				for _, m := range w.nodes {
					m.start().use()
				}
				for _, m := range w.nodes {
					m.becomesWhole()
				}
				var listed, refused, works atomic.Bool
				hookDisk(t, a.path("state"), func(op, path, _ string, _ int64) error {
					if filepath.Base(path) == list+".new" {
						listed.Store(true)
					}
					if !listed.Load() || works.Load() || op != tc.op || filepath.Base(path) != tc.file {
						return nil
					}
					refused.Store(true)
					return unix.EIO
				})
				n := a.holdsUntil(t, "hot", refused.Load)
				for range 100 {
					equal(t, b.position("hot") == n, false)
					time.Sleep(time.Millisecond)
				}
				if ends {
					a.stop()
					equal(t, b.position("hot") == n, false)
				}
				works.Store(true)
				check(t, a.exec("COMMIT"))
				if ends {
					a.start()
				}
				b.sees("hot", n)
				eventually(t, "no edit is on the list", func() bool {
					return a.listedChecksums(t) == 0 && a.number("SELECT seq - sealed_through FROM liken_state") == 0
				})
			})
		}
	}
}

// TestTheListStaysUntilTheChecksumsAreOnTheDisk looks at the order of the two. After a power
// cut between them, the row would have neither.
func TestTheListStaysUntilTheChecksumsAreOnTheDisk(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	n := a.holdsUntil(t, "hot", func() bool { return a.listedChecksums(t) > 0 })
	b.sees("hot", n)
	var unsynced, early atomic.Bool
	hookDisk(t, a.path("state"), func(op, path, _ string, _ int64) error {
		switch name := filepath.Base(path); {
		case name == store.FileName+"-wal" && op != "read":
			unsynced.Store(op != "sync")
		case name == databaseUID+".unsealed.new" && op == "write" && unsynced.Load():
			early.Store(true)
		}
		return nil
	})
	check(t, a.exec("COMMIT"))
	eventually(t, "no edit is on the list", func() bool { return a.listedChecksums(t) == 0 })
	equal(t, early.Load(), false)
}
