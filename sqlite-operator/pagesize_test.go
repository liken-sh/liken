package main

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

func (m *machine) hasPages(size int32) {
	m.w.t.Helper()
	eventually(m.w.t, m.name+" reports the size of its pages", func() bool { return m.api.copies(m.w.t)[m.name].Status.PageSize == size })
	equal(m.w.t, store.PageSizeOf(m.copyDir()), int(size))
}

func (w *world) wantPages(size int32) {
	d := aDatabase(firstSchema)
	d.Spec.PageSize = size
	w.api.put("databases", d)
}

// TestPagesOfAnotherSize has pods come and go on one node. The other nodes have none.
func TestPagesOfAnotherSize(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	w.wantPages(0)
	a, b := w.nodes["a"], w.nodes["b-keeper"]
	w.nodes["c-keeper"].start().use()
	b.start().use()
	b.program.kill()
	a.start().use()
	record := a.path("state/mounts/two.json")
	check(t, os.WriteFile(record, aRecord("pod"), 0o600))
	a.notify().durable(a.set("film", 1))
	a.becomesWhole()
	b.becomesWhole()
	a.hasPages(store.DefaultPageSize)
	before := a.saved()

	w.wantPages(1024)
	b.hasPages(1024)
	equal(t, len(b.rows()), 1)
	a.set("film", 2) // The pod goes on with its file.
	a.hasPages(store.DefaultPageSize)
	a.program.kill()
	dir, err := identityAt(a.copyDir())
	check(t, err)
	lock, err := lockCopy(a.path("state"), dir, shared)
	check(t, err)
	check(t, os.Remove(record))
	for range 100 {
		equal(t, store.PageSizeOf(a.copyDir()), store.DefaultPageSize) // The plugin still has the lock.
		time.Sleep(5 * time.Millisecond)
	}
	check(t, lock.Close())
	a.hasPages(1024)
	eventually(t, "a knows its file", func() bool { return a.saved().Inode == inodeOf(a.copyDir()) })
	after := a.saved()
	equal(t, after.Inode != before.Inode && after.Site == before.Site && after.Filled && after.Whole, true)
	equal(t, a.rows(), []string{"film 2"})

	a.use()
	a.set("film", 3)
	eventually(t, "b has the edit", func() bool { return slices.Equal(b.rows(), []string{"film 3"}) })
	a.program.kill()
	w.wantPages(0)
	a.hasPages(store.DefaultPageSize)
	b.hasPages(store.DefaultPageSize)
}
