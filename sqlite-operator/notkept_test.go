package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// TestADamagedFileThatCannotBeKept has a file with the only copy of an edit, and no
// place where the agent can keep it. A copy that is closed can be repaired, and an
// edit that is gone cannot.
func TestADamagedFileThatCannotBeKept(t *testing.T) {
	t.Parallel()
	const enough = math.MaxInt64 / 2
	for _, tc := range []struct {
		name    string
		blocks  func(b *machine, free *atomic.Int64)
		says    string
		ends    func(b *machine, free *atomic.Int64)
		edit    int // what the program finds after that, and -1 for nothing
		comesTo string
	}{
		{"until the disk has room", func(_ *machine, free *atomic.Int64) { free.Store(3 << 20) }, " MiB more",
			func(_ *machine, free *atomic.Int64) { free.Store(enough) }, 5, "CopyDamaged"},
		{"until the directory takes files", func(b *machine, _ *atomic.Int64) { os.Chmod(b.path("state/kept"), 0o500) }, "permission denied",
			func(b *machine, _ *atomic.Int64) { os.Chmod(b.path("state/kept"), 0o700) }, 5, "CopyDamaged"},
		{"until a person gives up the edits", func(_ *machine, free *atomic.Int64) { free.Store(3 << 20) }, "delete the files",
			func(b *machine, _ *atomic.Int64) {
				b.program.kill()
				for _, name := range []string{store.FileName, store.FileName + "-wal", store.FileName + "-shm"} {
					os.Remove(filepath.Join(b.copyDir(), name))
				}
			}, -1, "WentBack"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, "a-keeper", "b", "c-keeper")
			a, b := w.nodes["a-keeper"], w.nodes["b"]
			free := &atomic.Int64{}
			free.Store(enough)
			b.free = func(string) (int64, error) { return free.Load(), nil }
			for _, m := range w.nodes {
				m.start().use()
			}
			b.notify().durable(b.set("shared", 1))
			w.net.split([]string{"b"}, []string{"a-keeper", "c-keeper"}, true)
			for i := range 5 {
				b.set(fmt.Sprint("only-here", i, strings.Repeat("x", 900<<10)), 5) // together more than the room
			}
			eventually(t, "the row has its checksum", func() bool { return b.number("SELECT sealed_through = seq FROM liken_state") == 1 })
			b.stop()
			b.breakHeader()
			damaged := b.fileText()
			tc.blocks(b, free)
			w.net.split([]string{"b"}, []string{"a-keeper", "c-keeper"}, false)
			b.start()
			b.hasCondition(sqlite.Damaged, "True", sqlite.DamagedFileNotKept)
			b.hasCondition(sqlite.SafeToRemove, "False", sqlite.DamagedFileNotKept)
			w.api.hasEvent(t, "DatabaseCopy", w.api.copies(t)["b"].Name, sqlite.DamagedFileNotKept)
			eventually(t, "the condition says what a person can do", func() bool {
				for _, c := range w.api.copies(t)["b"].Status.Conditions {
					if c.Type == sqlite.Damaged {
						return strings.Contains(c.Message, tc.says) && strings.Contains(c.Message, b.copyDir())
					}
				}
				return false
			})
			a.notify().durable(a.set("meanwhile", 2)) // The other nodes go on.
			equal(t, b.fileText() == damaged, true)
			equal(t, b.mount(0) != nil, true)
			tc.ends(b, free)
			b.use()
			b.sees("meanwhile", 2)
			b.sees("shared", 1)
			equal(t, b.number("SELECT coalesce((SELECT position FROM plays WHERE id LIKE 'only-here4%'), -1)"), tc.edit)
			w.api.hasEvent(t, "DatabaseCopy", w.api.copies(t)["b"].Name, tc.comesTo)
			b.hasCondition(sqlite.Damaged, "False", "NoDamageFound")
		})
	}
}

func (m *machine) fileText() string {
	data, err := os.ReadFile(filepath.Join(m.copyDir(), store.FileName))
	check(m.w.t, err)
	return string(data)
}

// TestTheRoomForADamagedFile has a reserve that is given up only when that is enough.
func TestTheRoomForADamagedFile(t *testing.T) {
	const size = 1 << 20
	for _, tc := range []struct {
		name     string
		free     int64
		need     int64
		lacks    int64
		released bool
	}{
		{"there is room", 5 * size, 5 * size, 0, false},
		{"the reserve is enough", 5 * size, 6 * size, 0, true},
		{"the reserve is not enough", 5 * size, 7 * size, size, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			free := tc.free
			s := &space{dir: t.TempDir(), free: func(string) (int64, error) { return free, nil }, changed: func() {}}
			s.reserve = store.Reserve{Path: filepath.Join(s.dir, "reserve"), Size: size}
			s.keep()
			room := make(chan struct{}, 1)
			equal(t, s.makeRoom(tc.need, room), tc.lacks)
			equal(t, s.full(), tc.released)
			s.look()
			equal(t, len(room), 0)
			free = 8 * size
			s.look()
			equal(t, len(room) == 1, tc.lacks > 0)
		})
	}
}
