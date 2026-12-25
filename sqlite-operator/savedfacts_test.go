package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func newState(t *testing.T) state {
	t.Helper()
	s := state(t.TempDir())
	check(t, s.prepare())
	return s
}

func TestTheFactsComeBack(t *testing.T) {
	s := newState(t)
	f := facts{UID: mustUID(databaseUID), Namespace: "test", Name: "progress", Schema: firstSchema, Copies: 2, Durable: true,
		Peers: map[string]bool{"b": true, "c": false}, Inode: 5, Site: 7, Filled: true, Whole: true,
		upkeep: upkeep{Checked: map[string]time.Time{"plays": time.Unix(1_800_000_000, 0).UTC()}, CheckAt: time.Unix(1_800_086_400, 0).UTC()}}
	check(t, os.MkdirAll(s.copyDir(f.UID), 0o755))
	check(t, s.save(f))
	all, err := s.load()
	check(t, err)
	equal(t, len(all), 1)
	equal(t, all[0], f)
}

func TestFactsThatCannotBeRead(t *testing.T) {
	u := mustUID(databaseUID)
	another := facts{UID: uid{1}, Filled: true, Whole: true, Registered: true}
	for _, tc := range []struct {
		name   string
		damage func([]byte) []byte
	}{
		{"empty", func([]byte) []byte { return nil }},
		{"cut short", func(data []byte) []byte { return data[:len(data)-2] }},
		{"zeros", func(data []byte) []byte { return make([]byte, len(data)) }},
		{"null", func([]byte) []byte { return []byte("null") }},
		{"those of another copy", func([]byte) []byte { data, _ := json.Marshal(another); return data }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newState(t)
			check(t, os.MkdirAll(s.copyDir(u), 0o755))
			check(t, s.save(facts{UID: u, Name: "progress", Filled: true, Whole: true, Registered: true}))
			data, err := os.ReadFile(s.savedFile(u))
			check(t, err)
			check(t, os.WriteFile(s.savedFile(u), tc.damage(data), 0o600))
			all, err := s.load()
			check(t, err)
			equal(t, len(all), 1)
			equal(t, all[0], facts{UID: u, Peers: map[string]bool{}, unread: true})
		})
	}
}

// TestTheNamesInKept has directories that go there in the same second.
func TestTheNamesInKept(t *testing.T) {
	s, u, now := newState(t), mustUID(databaseUID), time.Unix(1_800_000_000, 0)
	put := func(contents string) string {
		check(t, os.MkdirAll(s.copyDir(u), 0o755))
		check(t, os.WriteFile(filepath.Join(s.copyDir(u), "file"), []byte(contents), 0o600))
		return s.copyDir(u)
	}
	for i, why := range []string{"deleted", "deleted", "removed", "removed", "damaged"} {
		put(why + strconv.Itoa(i))
		check(t, s.retire(u, why, now))
	}
	put("unread")
	unread, err := s.keep(s.copyDir(u), u, "unread", now)
	check(t, err)
	damaged, err := s.keep(unread, u, "damaged", now.Add(5*time.Second))
	check(t, err)
	equal(t, filepath.Base(damaged), "1800000005."+databaseUID+".damaged") // It keeps its time.
	entries, err := os.ReadDir(s.kept())
	check(t, err)
	equal(t, len(entries), 6)
	check(t, restored(s.restore(u)))
	last, err := os.ReadFile(filepath.Join(s.copyDir(u), "file"))
	check(t, err)
	equal(t, string(last), "deleted1")
	check(t, restored(s.restore(u))) // The copy is here, as when it could not be moved.
	last, err = os.ReadFile(filepath.Join(s.copyDir(u), "file"))
	check(t, err)
	equal(t, string(last), "deleted1")
}

func TestACopyOfADeletedDatabaseIsKeptForThirtyDays(t *testing.T) {
	s, u, now := newState(t), mustUID(databaseUID), time.Unix(1_800_000_000, 0)
	file := filepath.Join(s.copyDir(u), "database.sqlite")
	check(t, os.MkdirAll(s.copyDir(u), 0o755))
	check(t, os.WriteFile(file, []byte("rows"), 0o600))
	check(t, s.retire(u, "deleted", now))
	_, err := os.Stat(file)
	equal(t, os.IsNotExist(err), true)
	left, err := s.clean(time.Hour, nobody)
	check(t, err)
	equal(t, left, keepFor) // It was not here an hour ago, whatever its name says.
	left, err = s.clean(keepFor-time.Second, nobody)
	check(t, err)
	equal(t, left, time.Second)
	check(t, restored(s.restore(u))) // The same Database is back.
	_, err = os.Stat(file)
	check(t, err)
	check(t, s.retire(u, "deleted", now))
	check(t, os.Mkdir(filepath.Join(s.kept(), "of-a-person"), 0o700))
	_, err = s.clean(time.Hour, nobody)
	check(t, err)
	_, err = s.clean(keepFor, nobody)
	check(t, err)
	entries, err := os.ReadDir(s.kept())
	check(t, err)
	equal(t, len(entries), 1)
	equal(t, entries[0].Name(), "of-a-person")
}

func restored(_ facts, err error) error { return err }

// TestTheDamageOfACopyThatComesBack has a finding that no open of the file shows.
func TestTheDamageOfACopyThatComesBack(t *testing.T) {
	s, u, now := newState(t), mustUID(databaseUID), time.Unix(1_800_000_000, 0)
	broken := finding{Text: "a wrong index", Table: "plays"}
	check(t, os.MkdirAll(s.copyDir(u), 0o755))
	check(t, os.WriteFile(filepath.Join(s.copyDir(u), "database.sqlite"), []byte("rows"), 0o600))
	due := time.Unix(1_800_000_100, 0).UTC()
	check(t, s.save(facts{UID: u, upkeep: upkeep{Finding: broken, Checked: map[string]time.Time{"plays": due}, CheckAt: due}}))
	check(t, s.retire(u, "deleted", now))
	f, err := s.restore(u)
	check(t, err)
	equal(t, f.Finding, broken)
	equal(t, f.CheckAt, due)
	equal(t, f.Checked, map[string]time.Time{"plays": due})
	saved, err := s.read(u) // The agent can end now.
	check(t, err)
	equal(t, saved.Finding, broken)
	check(t, s.save(facts{UID: u})) // The repair is done.
	check(t, s.retire(u, "deleted", now))
	f, err = s.restore(u)
	check(t, err)
	equal(t, f.Finding, finding{})
}

func nobody(fileID) bool { return false }

func TestAKeptCopyStaysWhileAPodHasIt(t *testing.T) {
	s, u, now := newState(t), mustUID(databaseUID), time.Unix(1_800_000_000, 0)
	check(t, os.MkdirAll(s.copyDir(u), 0o755))
	dir, err := identityAt(s.copyDir(u))
	check(t, err)
	check(t, s.retire(u, "deleted", now))
	left := func(passed time.Duration, mounted func(fileID) bool) int {
		t.Helper()
		next, err := s.clean(passed, mounted)
		check(t, err)
		entries, err := os.ReadDir(s.kept())
		check(t, err)
		equal(t, next == 0, len(entries) == 0)
		return len(entries)
	}
	equal(t, left(0, nobody), 1)
	equal(t, left(keepFor, func(got fileID) bool { return got == dir }), 1)
	lock, err := lockCopy(string(s), dir, shared)
	check(t, err)
	equal(t, left(0, nobody), 1)
	check(t, lock.Close())
	equal(t, left(0, nobody), 0)
}

// TestARestoreMeetsTheEndOfTheThirtyDays runs both at once. Either the whole copy
// is back, or nothing of it.
func TestARestoreMeetsTheEndOfTheThirtyDays(t *testing.T) {
	t.Parallel()
	const files = 40
	s, u, now := newState(t), mustUID(databaseUID), time.Unix(1_800_000_000, 0)
	for i := range 200 {
		check(t, os.MkdirAll(s.copyDir(u), 0o755))
		for n := range files {
			check(t, os.WriteFile(filepath.Join(s.copyDir(u), strconv.Itoa(n)), nil, 0o600))
		}
		check(t, s.retire(u, "deleted", now.Add(time.Duration(i)*time.Second)))
		_, err := s.clean(0, nobody)
		check(t, err)
		done := make(chan error, 1)
		go func() {
			_, err := s.clean(keepFor, nobody)
			done <- err
		}()
		time.Sleep(time.Duration(i) * time.Microsecond)
		s.restore(u) // An error says that the other one has the copy.
		check(t, <-done)
		entries, err := os.ReadDir(s.copyDir(u))
		if err == nil {
			equal(t, len(entries), files)
		}
		check(t, os.RemoveAll(s.copyDir(u)))
	}
}

// TestAPresentCopyKeepsNoOlderOne has a pod with the copy of a Database, and an
// older copy of the same one that was removed.
func TestAPresentCopyKeepsNoOlderOne(t *testing.T) {
	s, u := newState(t), mustUID(databaseUID)
	check(t, os.MkdirAll(s.copyDir(u), 0o755))
	check(t, s.retire(u, "removed", time.Unix(1_800_000_000, 0)))
	check(t, os.MkdirAll(s.copyDir(u), 0o755))
	present, err := identityAt(s.copyDir(u))
	check(t, err)
	lock, err := lockCopy(string(s), present, shared)
	check(t, err)
	defer lock.Close()
	mounted := func(got fileID) bool { return got == present }
	_, err = s.clean(0, mounted)
	check(t, err)
	_, err = s.clean(keepFor, mounted)
	check(t, err)
	entries, err := os.ReadDir(s.kept())
	check(t, err)
	equal(t, len(entries), 0)
}

// TestAStateOnAnotherDisk has inodes that were given again, so the one in the
// facts is that of an older copy by accident.
func TestAStateOnAnotherDisk(t *testing.T) {
	s, u := newState(t), mustUID(databaseUID)
	older := s.kept() + "/1000." + databaseUID + ".removed"
	check(t, os.Mkdir(older, 0o700))
	check(t, os.WriteFile(older+"/database.sqlite", nil, 0o600))
	check(t, os.Mkdir(s.copyDir(u), 0o755))
	check(t, s.save(facts{UID: u, Name: "progress", Inode: inodeOf(older), Registered: true}))
	done, _, err := s.finishRemovals()
	check(t, err)
	equal(t, len(done), 0)
}

// TestADamagedFileThatWasNotReadStays has the names that can be the only copy of an
// edit. Only the end of the Database lets them go.
func TestADamagedFileThatWasNotReadStays(t *testing.T) {
	for _, tc := range []struct {
		name, why string
		deleted   bool
		stays     bool
	}{
		{"it gave everything", salvagedFile, false, false},
		{"it was not read", unreadFile, false, true},
		{"it did not give everything", incompleteFile, false, true},
		{"its Database is gone", unreadFile, true, false},
		{"its Database is gone, and it did not give everything", incompleteFile, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, u := newState(t), mustUID(databaseUID)
			file := filepath.Join(s.kept(), "1800000000."+databaseUID+"."+tc.why)
			check(t, os.Mkdir(file, 0o700))
			if tc.deleted {
				check(t, os.Mkdir(filepath.Join(s.kept(), "1800000001."+databaseUID+".deleted"), 0o700))
			}
			for range 3 {
				_, err := s.clean(keepFor, nobody)
				check(t, err)
			}
			needed, err := s.needed(u)
			check(t, err)
			equal(t, len(needed) == 1, tc.stays)
			_, err = os.Stat(file)
			equal(t, err == nil, tc.stays)
		})
	}
}

// TestTheFindingOfACopyThatComesBack has two ways in which it could be forgotten. The
// copy would then open with an index that is known to be damaged.
func TestTheFindingOfACopyThatComesBack(t *testing.T) {
	broken := finding{Text: "a wrong index", Table: "plays"}
	begin := time.Unix(1_800_000_000, 0)
	for _, tc := range []struct {
		name    string
		happens func(t *testing.T, s state, u uid)
	}{
		{"an earlier copy ends its 30 days", func(t *testing.T, s state, u uid) {
			check(t, s.save(facts{UID: u}))
			check(t, s.retire(u, "removed", begin))
			cleans(t, s, 0)
			cleans(t, s, 10*24*time.Hour)
			check(t, os.MkdirAll(s.copyDir(u), 0o755))
			check(t, s.save(facts{UID: u, upkeep: upkeep{Finding: broken}}))
			check(t, s.retire(u, "deleted", begin.Add(10*24*time.Hour)))
			cleans(t, s, 0)
			cleans(t, s, 21*24*time.Hour)
		}},
		{"the copy could not be moved away", func(t *testing.T, s state, u uid) {
			check(t, s.save(facts{UID: u, upkeep: upkeep{Finding: broken}}))
			hookDisk(t, string(s), func(op, _, _ string, _ int64) error {
				if op == "rename" {
					return unix.EIO
				}
				return nil
			})
			equal(t, s.retire(u, "deleted", begin) != nil, true)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, u := newState(t), mustUID(databaseUID)
			check(t, os.MkdirAll(s.copyDir(u), 0o755))
			tc.happens(t, s, u)
			f, err := s.restore(u)
			check(t, err)
			equal(t, f.Finding, broken)
		})
	}
}

func cleans(t *testing.T, s state, passed time.Duration) {
	t.Helper()
	_, err := s.clean(passed, nobody)
	check(t, err)
}
