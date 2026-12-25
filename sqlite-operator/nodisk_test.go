package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// TestARepairOnADiskThatTakesNothing has a disk with no free block at all, not even in
// the reserve, and one that the kernel made read-only after an error. Both stay like
// that from a step of the repair on, until a person comes. Nothing that the agent
// writes for itself may stand between the damage and what it tells that person.
func TestARepairOnADiskThatTakesNothing(t *testing.T) {
	images := brokenCopies(t)
	for i, damage := range damages {
		for _, refuses := range []struct {
			name      string
			with      unix.Errno
			says      string
			condition string
		}{
			{"no free block", unix.ENOSPC, "MiB more", sqlite.DiskFull},
			{"read-only", unix.EROFS, "read-only", sqlite.DiskFailed},
		} {
			for _, step := range []string{"open", "marked", "aside", "emptied", "reading"} {
				if step == "open" && damage.name == "an index" {
					continue // Only a check finds this damage, and the copy has to be open for one.
				}
				// The file has too few edits, so it needs a new site before it can open. Or its
				// log has edits after a damaged place, and the first commit would go over
				// them. Nobody can look for damage before the disk takes a write.
				needsWrite := step == "open" && (damage.lacks || damage.name == "the log and a page")
				t.Run(damage.name+", "+refuses.name+" from "+step, func(t *testing.T) {
					t.Parallel()
					m, disk := repairWorld(t, images[i].dir, damage.short)
					disk.refuses, disk.refusesAt = refuses.with, step
					m.free = func(string) (int64, error) {
						if refuses.with == unix.ENOSPC && disk.takesNothing() {
							return 0, nil
						}
						return math.MaxInt64 / 2, nil
					}
					m.start()
					defer func() {
						if t.Failed() {
							t.Logf("finding %+v, conditions %+v", m.saved().Finding, m.w.api.copies(t)[m.name].Status.Conditions)
						}
					}()
					eventually(t, "the agent says that a person has to act", func() bool {
						c := m.w.api.copies(t)[m.name]
						return c.WaitsForPerson()
					})
					switch {
					case needsWrite:
						m.hasCondition(refuses.condition, "True", "")
						m.hasCondition(sqlite.SafeToRemove, "False", refuses.condition)
					case step == "open" || step == "marked":
						m.hasCondition(sqlite.Damaged, "True", sqlite.DamagedFileNotKept)
						m.hasCondition(sqlite.Damaged, "True", refuses.says)
						m.w.api.hasEvent(t, "DatabaseCopy", m.w.api.copies(t)[m.name].Name, sqlite.DamagedFileNotKept)
					default: // The file is empty, and its rows are only in the damaged one in kept/.
						m.hasCondition(sqlite.Damaged, "True", sqlite.FileDamaged)
						if refuses.condition == sqlite.DiskFull {
							m.hasCondition(sqlite.DiskFull, "True", "has not read these damaged files to their end, and tries again. Keep them")
							equal(t, strings.Contains(m.condition(sqlite.DiskFull).Message, "Delete them"), false)
						}
					}
					if !needsWrite { // There, a mount waits long, and the pauses grow.
						equal(t, m.mount(0) != nil, true)
					}
					equal(t, m.ended.Load(), false)

					disk.takesAll()
					m.keepsTheEdits(t, nil, images[i].rows, damage.lacks)
				})
			}
		}
	}
}

// TestOneErrorWhileAFileIsEmptied has a disk that fails once. The next try goes well,
// and reads the rows back for long. One error calls no person in that time.
func TestOneErrorWhileAFileIsEmptied(t *testing.T) {
	images := brokenCopies(t)
	const dir = "state/copies/*-2222-4333-8444-*/database.sqlite"
	for i, damage := range damages[:2] {
		for _, use := range []diskUse{{"aside", "write", dir}, {"aside", "sync", dir}, {"aside", "sync", dir + "-wal"}} {
			t.Run(damage.name+", "+use.op+" of "+use.file[len(dir)-len("database.sqlite"):], func(t *testing.T) {
				t.Parallel()
				m, disk := repairWorld(t, images[i].dir, false, diskFault{onError, use, 1})
				reads, first := make(chan struct{}), sync.Once{}
				m.reading = make(chan struct{})
				m.beside = func(step string) {
					if step == "reading" {
						first.Do(func() { close(reads) })
					}
				}
				m.start()
				select {
				case <-reads:
				case <-time.After(within):
					t.Fatal("the agent does not read the rows back")
				}
				_, left, _ := disk.state()
				equal(t, left, 0)
				for range 50 {
					equal(t, new(m.w.api.copies(t)[m.name]).WaitsForPerson(), false)
					time.Sleep(2 * time.Millisecond)
				}
				close(m.reading)
				eventually(t, "the copy opens", func() bool { return m.copyIs(true) })
				m.hasCondition(sqlite.Damaged, "False", "")
			})
		}
	}
}

// TestAHealthyCopyWhoseDiskTakesNothing has a copy that has to wait for its disk. The
// node of another one cannot go meanwhile, although the closed file has every edit too. With
// room again, the copy opens without anybody's help.
func TestAHealthyCopyWhoseDiskTakesNothing(t *testing.T) {
	for _, tc := range []struct {
		with unix.Errno
		says string
	}{{unix.ENOSPC, sqlite.DiskFull}, {unix.EROFS, sqlite.DiskFailed}} {
		t.Run(tc.says, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "a-keeper", "b-keeper", "c-keeper")
			a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
			b.disk = newBadDisk(t, b.dir)
			b.free = func(string) (int64, error) {
				if tc.with == unix.ENOSPC && b.disk.takesNothing() {
					return 0, nil
				}
				return math.MaxInt64 / 2, nil
			}
			for _, m := range w.nodes {
				m.start().use()
			}
			a.notify().durable(a.set("before", 1))
			for _, m := range w.nodes {
				m.keeperBecomesReady()
			}
			a.hasCondition(sqlite.SafeToEvict, "True", "HeldElsewhere")

			b.disk.refuse(tc.with)
			a.set("during", 2)
			b.hasCondition(sqlite.SafeToEvict, "False", tc.says)
			a.hasCondition(sqlite.SafeToEvict, "False", "NotHeldElsewhere")
			equal(t, b.keeperSays() != nil, true)

			b.disk.takesAll()
			b.sees("during", 2)
			b.keeperBecomesReady()
			b.hasCondition(sqlite.SafeToEvict, "True", "HeldElsewhere")
			a.hasCondition(sqlite.SafeToEvict, "True", "HeldElsewhere")
		})
	}
}

// TestADamageThatAFullDiskHides has a file that is damaged while nobody reads it, and a
// full disk that closes the copy first. Until the disk has room, the agent only knows of
// the disk. Then it finds the damage, and brings back the row that no other node has.
func TestADamageThatAFullDiskHides(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "b-keeper")
	b := w.nodes["b-keeper"]
	b.disk = newBadDisk(t, b.dir)
	b.free = func(string) (int64, error) {
		if b.disk.takesNothing() {
			return 0, nil
		}
		return math.MaxInt64 / 2, nil
	}
	b.start().use()
	b.set("only-here", 5)
	eventually(t, "the row has its checksum", func() bool { return b.number("SELECT sealed_through = seq FROM liken_state") == 1 })
	b.closes(fmt.Errorf("committing: %w", sqlite3.IOERR), func() {
		b.breakHeader()
		b.disk.refuse(unix.ENOSPC)
	})
	b.hasCondition(sqlite.DiskFull, "True", "")
	b.hasCondition(sqlite.SafeToRemove, "False", sqlite.DiskFull)
	equal(t, string(b.condition(sqlite.Damaged).Status) != "True", true)

	b.disk.takesAll()
	b.agent.Load().space.look() // It comes every 10 seconds.
	eventually(t, "the file was repaired", b.repaired)
	w.api.hasEvent(t, "DatabaseCopy", w.api.copies(t)["b-keeper"].Name, "CopyDamaged")
	b.sees("only-here", 5)
}

// refuse begins now, at whatever step.
func (b *badDisk) refuse(with error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refuses, b.refusing = with, true
}

func (b *badDisk) takesNothing() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.refusing
}

func (b *badDisk) takesAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refuses, b.refusing = nil, false
}
