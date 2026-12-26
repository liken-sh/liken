package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

func TestTheNextReadOfADamagedFile(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, tc := range []struct {
		name string
		read nextRead
		want time.Duration // after now
	}{
		{"it was never read", nextRead{}, 0},
		{"a read just failed", nextRead{now, time.Hour, "boot-1"}, time.Hour},
		{"the pause is over", nextRead{now.Add(-3 * time.Hour), 2 * time.Hour, "boot-1"}, -time.Hour},
		{"the machine started again", nextRead{now, time.Hour, "boot-0"}, 0},
		{"the clock went back", nextRead{now.Add(48 * time.Hour), time.Hour, "boot-1"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) { equal(t, tc.read.due(now, "boot-1").Sub(now), tc.want) })
	}
}

// TestThePausesOfABadDisk has reads that fail each time.
func TestThePausesOfABadDisk(t *testing.T) {
	a := &nodeAgent{state: newState(t), cfg: agentConfig{RunDir: t.TempDir(), Pace: agentPace{}.orDefaults()}, databases: map[uid]*database{}}
	d := newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}})
	for _, want := range []time.Duration{1, 2, 4, 8, 16, 24, 24} {
		d.readLater("1800000000")
		equal(t, d.Rereads["1800000000"].Pause, want*time.Hour)
	}
	// The next agent does not begin again.
	next := newDatabase(t.Context(), a, facts{UID: d.uid, Peers: map[string]bool{}})
	equal(t, next.Rereads["1800000000"].Pause, 24*time.Hour)
}

func TestWhichFileANewerOneHas(t *testing.T) {
	for _, tc := range []struct {
		name            string
		oldDB, oldLog   string
		newDB, newLog   string
		covers, removed bool // removed is when the older one is also the oldest
	}{
		{"the same files", "rows", "log", "rows", "log", true, true},
		{"a longer log", "rows", "log", "rows", "log and more", true, false},
		{"a shorter log", "rows", "log and more", "rows", "log", false, false},
		{"another log", "rows", "log", "rows", "lag", false, false},
		{"a longer database", "rows", "", "rows and more", "", false, false},
		{"an empty database", "rows", "log", "", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newState(t)
			put := func(second, database, log string) string {
				dir := filepath.Join(s.kept(), second+"."+databaseUID+".unread")
				check(t, errors.Join(os.Mkdir(dir, 0o700), os.WriteFile(filepath.Join(dir, store.FileName), []byte(database), 0o600),
					os.WriteFile(filepath.Join(dir, store.FileName+"-wal"), []byte(log), 0o600)))
				return dir
			}
			older, newer := put("1800000000", tc.oldDB, tc.oldLog), put("1800000001", tc.newDB, tc.newLog)
			got, err := covers(t.Context(), newer, older)
			check(t, err)
			equal(t, got, tc.covers)
			a := &nodeAgent{state: s, cfg: agentConfig{RunDir: t.TempDir()}, databases: map[uid]*database{}}
			d := newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}})
			check(t, d.removeCovered(t.Context(), newer))
			_, err = os.Stat(older)
			equal(t, err != nil, tc.removed)
			_, err = os.Stat(newer)
			check(t, err)
		})
	}
}

// failReads makes every read below a directory fail until the result is false.
func failReads(t *testing.T, dir string) *atomic.Bool {
	bad := &atomic.Bool{}
	bad.Store(true)
	hookDisk(t, dir, func(op, _, _ string, _ int64) error {
		if op == "read" && bad.Load() {
			return unix.EIO
		}
		return nil
	})
	return bad
}

// changes is how many changes the API server has had, for wasSafe.
func (c *controlPlane) changes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.history)
}

// wasSafe reports whether a DatabaseCopy ever said SafeToRemove after a time in the
// history of the API server.
func (c *controlPlane) wasSafe(t *testing.T, name string, since int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.ContainsFunc(c.history[since:], func(change clusterChange) bool {
		var held sqlite.DatabaseCopy
		if change.resource != "databasecopies" {
			return false
		}
		check(t, runtime.DefaultUnstructuredConverter.FromUnstructured(change.object.Object, &held))
		return held.Spec.Node == name && slices.ContainsFunc(held.Status.Conditions, func(c sqlite.Condition) bool {
			return c.Type == sqlite.SafeToRemove && string(c.Status) == "True"
		})
	})
}

// TestADamagedFileOnABadDisk has a file that the disk does not give back for a
// while, with the only copy of an edit. The copy itself is healthy and has
// everything from the others, but nobody may remove the disk.
func TestADamagedFileOnABadDisk(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b", "c-keeper")
	w.pace.Reread = 50 * time.Millisecond
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	b, others := w.nodes["b"], []string{"a-keeper", "c-keeper"}
	w.net.split([]string{"b"}, others, true)
	b.set("only-here", 5)
	eventually(t, "the row has its checksum", func() bool { return b.number("SELECT sealed_through = seq FROM liken_state") == 1 })
	b.stop()
	b.breakHeader()
	bad := failReads(t, b.path("state/kept"))
	since := w.api.changes()
	b.start()
	eventually(t, "the file could not be read", func() bool { return len(b.saved().Rereads) == 1 })
	b.hasCondition(sqlite.DiskFailed, "True", "")
	w.net.split([]string{"b"}, others, false)
	b.becomesWhole()
	b.notify().durable(b.set("after", 6))
	b.hasCondition(sqlite.SafeToRemove, "False", damagedFileNotRead)
	b.stop()
	b.start()
	b.hasCondition(sqlite.Ready, "True", "")
	b.notify().durable(b.set("after-a-start", 7))
	b.hasCondition(sqlite.SafeToRemove, "False", damagedFileNotRead)
	equal(t, b.position("only-here"), -1)

	// The copy reads the file again by itself, and the program goes on.
	bad.Store(false)
	b.sees("only-here", 5)
	w.nodes["a-keeper"].sees("only-here", 5)
	equal(t, w.api.wasSafe(t, "b", since), false)

	// The file had no header, so nobody can prove that nothing else was in it.
	eventually(t, "the file has its last name", func() bool { return len(b.keptFiles(incompleteFile)) == 1 })
	check(t, os.RemoveAll(b.path("state/kept/"+b.keptFiles(incompleteFile)[0])))
	b.hasCondition(sqlite.SafeToRemove, "True", "")
	b.stop()
	b.start()
}
