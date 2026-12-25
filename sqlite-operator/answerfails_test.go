package main

import (
	"math"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// TestAPeerThatCannotRepairItsAnswer has a new copy that fills from a peer. A row of the
// peer has a wrong leaf number, which only the comparison finds. The peer has to repair it
// before it answers, and its disk does not take the write.
func TestAPeerThatCannotRepairItsAnswer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		with  unix.Errno
		says  string
		nodes []string
	}{
		{"a full disk, and no other peer", unix.ENOSPC, sqlite.DiskFull, []string{"a", "b-keeper"}},
		{"a disk that fails, and no other peer", unix.EROFS, sqlite.DiskFailed, []string{"a", "b-keeper"}},
		{"a full disk, and another peer", unix.ENOSPC, sqlite.DiskFull, []string{"a", "b-keeper", "c-keeper"}},
		{"a disk that fails, and another peer", unix.EROFS, sqlite.DiskFailed, []string{"a", "b-keeper", "c-keeper"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, tc.nodes...)
			a, b, c := w.nodes["a"], w.nodes["b-keeper"], w.nodes["c-keeper"]
			b.disk = newBadDisk(t, b.dir)
			var refused atomic.Int64
			hookDisk(t, b.dir, func(op, path, from string, at int64) error {
				err := b.disk.use(op, path, from, at)
				if err != nil && strings.HasPrefix(filepath.Base(path), store.FileName) {
					refused.Add(1)
				}
				return err
			})
			b.free = func(string) (int64, error) {
				if tc.with == unix.ENOSPC && b.disk.takesNothing() {
					return 0, nil
				}
				return math.MaxInt64 / 2, nil
			}
			b.start().use()
			b.becomesWhole()
			b.set("before", 1)
			if c != nil {
				c.start().use()
				c.becomesWhole()
				c.sees("before", 1)
			}
			eventually(t, "the row has its checksum", func() bool {
				return b.number("SELECT liken_sealed FROM liken_sync_plays WHERE id = 'before'") == 1
			})
			leaf := b.number("SELECT liken_leaf FROM liken_sync_plays WHERE id = 'before'")
			check(t, b.withoutTriggers("UPDATE liken_sync_plays SET liken_leaf = (liken_leaf + 1) % 65536"))
			b.disk.refuse(tc.with)

			a.start().use()
			b.hasCondition(tc.says, "True", "")
			if c != nil {
				a.sees("before", 1)
				a.hasCondition(sqlite.CaughtUp, "True", "")
			} else {
				a.hasCondition(sqlite.CaughtUp, "False", "b-keeper")
			}
			// The pauses between the tries get longer. Without them, a second has hundreds.
			before := refused.Load()
			time.Sleep(time.Second)
			equal(t, refused.Load()-before < 20, true)

			b.disk.takesAll()
			a.sees("before", 1)
			a.hasCondition(sqlite.CaughtUp, "True", "")
			eventually(t, "the peer repairs the number", func() bool {
				return b.number("SELECT liken_leaf FROM liken_sync_plays WHERE id = 'before'") == leaf
			})
			equal(t, b.number("SELECT count(*) FROM liken_sync_plays WHERE liken_at < 0"), 0)
		})
	}
}
