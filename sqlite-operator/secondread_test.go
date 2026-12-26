package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// ask runs f in the loop of the copy. An error ends the loop, as one of the
// store does.
func (m *machine) ask(f func(*live) error) {
	agent := m.agent.Load()
	agent.mu.Lock()
	d := agent.databases[mustUID(databaseUID)]
	agent.mu.Unlock()
	d.box.do(f)
}

// closes ends the open copy with an error, after f ran. The copy does nothing for itself
// during f, so nothing of it comes between the changes that f makes.
func (m *machine) closes(with error, f func()) {
	waits, done := make(chan struct{}), make(chan struct{})
	m.ask(func(*live) error { close(waits); <-done; return with })
	<-waits
	defer close(done)
	f()
}

// posted counts the Events with a reason. A repeat raises the count of one.
func (a *controlPlane) posted(reason string) (n int) {
	for _, e := range a.events.List() {
		if e.Reason == reason {
			n += int(e.Count)
		}
	}
	return n
}

// TestAnErrorIsNoProofOfDamage has a healthy file and the errors of a store.
func TestAnErrorIsNoProofOfDamage(t *testing.T) {
	t.Parallel()
	corrupt := fmt.Errorf("%w: %w", store.ErrDamaged, sqlite3.CORRUPT)
	w := newWorld(t, "a-keeper", "b-keeper")
	w.pace.Memory = 300 * time.Millisecond
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	b.becomesWhole()

	b.ask(func(*live) error { return store.ErrMemory })
	b.hasCondition(sqlite.Ready, "False", "OutOfMemory")
	b.hasCondition(sqlite.Ready, "True", "")
	b.notify().durable(b.set("after it had no memory", 1))

	// The store found values that contradict each other, as after one wrong page.
	b.ask(func(*live) error { return fmt.Errorf("%w: a counter went back", store.ErrDamaged) })
	eventually(t, "a second read found no damage", func() bool { return w.api.posted("DamageNotConfirmed") == 1 })
	b.hasCondition(sqlite.Ready, "True", "")
	b.notify().durable(b.set("after one report of damage", 2))
	equal(t, w.api.posted("CopyDamaged"), 0)
	equal(t, b.saved().Whole, true)

	b.ask(func(*live) error { return corrupt }) // The second report counts, because a check can miss damage.
	eventually(t, "the file was repaired", func() bool { return w.api.posted("CopyDamaged") == 1 })
	b.sees("after one report of damage", 2)
	b.becomesWhole()

	b.ask(func(*live) error { return corrupt }) // The new file has its own reports.
	eventually(t, "a second read of the new file found no damage", func() bool { return w.api.posted("DamageNotConfirmed") == 2 })
}

// TestARepairWithoutMemory has a file that is damaged, and a repair whose
// first try runs out of memory.
func TestARepairWithoutMemory(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	w.pace.Memory = 500 * time.Millisecond
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	b.notify().durable(b.set("kept", 4))
	b.stop()
	b.breakHeader()
	b.noMemory.Store(true)
	b.start()
	b.hasCondition(sqlite.Ready, "False", "OutOfMemory")
	for _, c := range w.api.copies(t)[b.name].Status.Conditions {
		equal(t, c.Type == sqlite.Damaged && c.Status == "True", false)
	}
	b.sees("kept", 4)
	b.becomesWhole()
	eventually(t, "the Event of the repair arrived", func() bool { return w.api.posted("CopyDamaged") == 1 })
}

func TestAReadWithLittleMemory(t *testing.T) {
	dir := t.TempDir()
	aFile(t, dir, `CREATE TABLE t(k TEXT NOT NULL PRIMARY KEY); INSERT INTO t VALUES (hex(randomblob(4000000)))`)
	little := sqlite3.WithMaxMemory(t.Context(), 4<<20)
	r := checkOldest(little, dir, nil, readsAtOnce)
	equal(t, errors.Is(r.err, store.ErrMemory), true)
	equal(t, errors.Is(r.err, store.ErrDamaged), false)
	equal(t, errors.Is(r.err, sqlite3.BUSY), false) // Its connection could close.

	defer func() { equal(t, strings.Contains(fmt.Sprint(recover()), "another"), true) }()
	withMemory(func() error { panic("another reason") })
}

// TestTheDamageBehindTheLackOfMemory has a table that the check cannot read
// with so little memory, and a broken page somewhere else.
func TestTheDamageBehindTheLackOfMemory(t *testing.T) {
	dir := t.TempDir()
	aFile(t, dir, `CREATE TABLE a(k); INSERT INTO a VALUES (1); CREATE TABLE b(k TEXT NOT NULL PRIMARY KEY); INSERT INTO b VALUES (hex(randomblob(4000000)))`)
	file, err := os.OpenFile(filepath.Join(dir, store.FileName), os.O_RDWR, 0)
	check(t, err)
	_, err = file.WriteAt([]byte{0xff}, store.DefaultPageSize) // The table a begins on the second page.
	check(t, errors.Join(err, file.Close()))
	r := checkOldest(sqlite3.WithMaxMemory(t.Context(), 4<<20), dir, map[string]time.Time{"a": time.Now()}, readsAtOnce)
	equal(t, r.table, "b")
	equal(t, errors.Is(r.err, store.ErrDamaged), true)
}

func TestACheckLeavesTheLog(t *testing.T) {
	dir := t.TempDir()
	aFile(t, dir, `CREATE TABLE t(k)`)
	check(t, checkFile(t.Context(), dir, "PRAGMA integrity_check(1)"))
	_, err := os.Stat(filepath.Join(dir, store.FileName+"-wal"))
	check(t, err)
}

// TestALongRepair has a damaged file whose reading takes long, as that of a
// large file does.
func TestALongRepair(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	w.pace.Mount = 300 * time.Millisecond
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	b.becomesWhole()
	w.net.split([]string{a.name}, []string{b.name}, true)
	b.set("only-on-b", 6)
	// Without its header, a file is believed only when a row has a checksum.
	eventually(t, "the row has its checksum", func() bool { return b.number("SELECT sealed_through = seq FROM liken_state") == 1 })
	b.stop()
	b.breakHeader()
	b.reading = make(chan struct{})
	b.start()

	b.hasCondition(sqlite.Ready, "False", "Repairing")
	// The agent serves the other copies, so its pod is ready. Only what this
	// copy says about itself holds a drain up.
	eventually(t, "the agent is ready", func() bool { return b.agentReady() == nil })
	b.hasCondition(sqlite.SafeToEvict, "False", sqlite.Repairing)
	b.hasCondition(sqlite.SafeToRemove, "False", sqlite.Repairing)
	err := b.mount(0)
	equal(t, err != nil && strings.Contains(err.Error(), "reads back the rows"), true)
	asks := b.notify()
	asks.send(`{"ready":{}}`)
	n := asks.answer()
	equal(t, *n.Ready, false)
	equal(t, n.Reason, "Repairing")

	began := time.Now()
	b.stop() // It does not wait for the read.
	equal(t, time.Since(began) < 10*time.Second, true)

	b.start() // This one finds the copied file, and nothing to repair.
	asks = b.notify()
	eventually(t, "the next agent says it too", func() bool {
		asks.send(`{"ready":{}}`)
		return asks.answer().Reason == "Repairing"
	})
	b.stop()

	close(b.reading)
	b.start().use()
	b.sees("only-on-b", 6)
	b.hasCondition(sqlite.Ready, "False", "Filling")
	w.net.split([]string{a.name}, []string{b.name}, false)
	b.becomesWhole()
	b.hasCondition(sqlite.Ready, "True", "")
	b.hasCondition(sqlite.SafeToEvict, "False", "NotHeldElsewhere") // There is only one other copy.
}

// TestADamagedFileAfterItWasRead keeps a file that did not give everything, also
// when the disk is short.
func TestADamagedFileAfterItWasRead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		free  int64
		found store.Salvaged
		stays string // the last part of its name, when the file stays
		full  string // the reason of DiskFull
	}{
		{"it gave everything", 1 << 40, store.Salvaged{}, "damaged", "ReserveKept"},
		{"it gave everything, and the disk is short", 0, store.Salvaged{}, "", "ReserveKept"},
		{"the time ended, and the disk is short", 0, store.Salvaged{Stopped: true}, "incomplete", "DamagedFilesKept"},
		{"a page was damaged, and the disk is short", 0, store.Salvaged{Problems: []string{"page 7"}}, "incomplete", "DamagedFilesKept"},
		{"a row was damaged", 1 << 40, store.Salvaged{Rows: 7, Seen: 8}, "incomplete", "ReserveKept"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newState(t)
			a := &nodeAgent{state: s, cfg: agentConfig{RunDir: t.TempDir()}, retired: make(chan struct{}, 1), databases: map[uid]*database{},
				space: &space{dir: t.TempDir(), free: func(string) (int64, error) { return tc.free, nil }, reserve: store.Reserve{Size: 1 << 20}}}
			d := newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}})
			f := keptFile{filepath.Join(s.kept(), "1800000000."+databaseUID+".unread"), "1800000000", unreadFile}
			check(t, os.MkdirAll(f.dir, 0o700))
			check(t, d.wasRead(f, tc.found))
			_, err := os.Stat(f.dir)
			equal(t, errors.Is(err, os.ErrNotExist), true)
			files, err := s.damagedFiles(d.uid, salvagedFile, incompleteFile)
			check(t, err)
			names := []string{}
			for _, f := range files {
				names = append(names, f.why)
			}
			equal(t, strings.Join(names, " "), tc.stays)
			list, _ := d.conditions(shown{})
			at := slices.IndexFunc(list, func(c sqlite.Condition) bool { return c.Type == sqlite.DiskFull })
			equal(t, list[at].Reason, tc.full)
			equal(t, strings.Contains(list[at].Message, databaseUID+".incomplete"), tc.full == "DamagedFilesKept")
		})
	}
}
