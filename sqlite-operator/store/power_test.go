package store

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3/vfs"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// cutEvery makes the test cut the power at each tenth step of the disk. Each
// case starts at another step. With 1 it cuts at every step.
var cutEvery = flag.Int("cuts.every", 10, "cut the power at one step of the disk in this many. With 1, a lost block without salts is also in every place")

// cutSeed chooses the writes that a cut loses.
var cutSeed = flag.Uint64("cuts.seed", 1, "the seed of the power cuts")

// promise is a commit that must be there after a power cut at any later
// step of the disk.
type promise struct {
	step int
	n    int64
}

// The program writes two rows in each transaction, so a half of one shows.
const powerCommits = 25

// powerHistory runs a program and the agent on one disk: commits, merges,
// seals, syncs, and checkpoints.
func powerHistory(t *testing.T, d *disk, synchronous string, agentSyncs bool) (start int, promises []promise) {
	s, err := open(t.Context(), Options{Schema: readSchema(t, small), BootID: testBoot}, diskFiles{d})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := openProgram(diskFiles{d}.name())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	must(t, c, `PRAGMA synchronous = `+synchronous)
	start = len(d.log)
	for n := int64(1); n <= powerCommits; n++ {
		must(t, c, fmt.Sprintf(`INSERT INTO t VALUES ('a%d', '%d'), ('b%d', hex(randomblob(%d)))`, n, n, n, n*37%900))
		if agentSyncs {
			if err := s.Sync(); err != nil {
				t.Fatal(err)
			}
		}
		promises = append(promises, promise{len(d.log), n})
		if n%3 == 0 {
			sealAll(t, s)
		}
		if n%8 == 0 {
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
		}
		if n%10 == 0 {
			emptyLog(t, s, 0, time.Second)
		}
	}
	return start, promises
}

// sealAll does what a seal of the agent does.
func sealAll(t *testing.T, s *Store) {
	t.Helper()
	if err := s.Update(func(tx replica.Tx) (err error) {
		walk := tx.Changes(0, func(c replica.Change) bool {
			if !c.Sealed {
				err = tx.Seal(c.Key, c.Seq, c.Row.Sum())
			}
			return err == nil
		})
		state, read := tx.State()
		if err := errors.Join(err, walk, read); err != nil {
			return err
		}
		state.SealedThrough = state.Seq
		return tx.SetState(state)
	}); err != nil {
		t.Fatal(err)
	}
}

// survey opens the copy after a cut, and says what it has.
type survey struct {
	pairs   int64 // whole transactions, counted from the first
	torn    bool  // half a transaction, or a gap before a later one
	damaged int   // sealed rows that do not match their checksum
	shadow  int   // rows whose version disagrees about whether they exist
}

func surveyAfterCut(t *testing.T, schema *Schema, d *disk) (found survey, err error) {
	s, err := open(t.Context(), Options{Schema: schema, BootID: "boot-2"}, diskFiles{d})
	if err != nil {
		return found, err
	}
	defer s.Close()
	if !s.HasNewSite() {
		t.Error("the copy kept its site after the power cut")
	}
	rows := map[string]bool{}
	err = s.View(func(tx replica.Tx) error {
		return tx.Changes(0, func(c replica.Change) bool {
			rows[string(c.Key.Values[0].Bytes)] = !c.Version.Dead
			if c.Sealed && c.Sum != c.Row.Sum() {
				found.damaged++
			}
			if c.Version.Dead {
				found.shadow++ // The history deletes nothing.
			}
			return true
		})
	})
	for rows[fmt.Sprint("a", found.pairs+1)] && rows[fmt.Sprint("b", found.pairs+1)] {
		found.pairs++
	}
	found.torn = int64(len(rows)) != 2*found.pairs
	return found, err
}

func TestPowerCuts(t *testing.T) {
	t.Parallel()
	for i, c := range []struct {
		name, synchronous string
		agentSyncs, lies  bool
		// unsafe is whether the program breaks the rules of SQLite, so a cut
		// can damage the file. Then the test checks that Open always ends
		// with a copy or with ErrDamaged, and counts what it finds.
		unsafe bool
	}{
		{"FULL with no sync of the agent", "FULL", false, false, false},
		{"NORMAL and the agent syncs before it sends", "NORMAL", true, false, false},
		{"OFF and only the agent moves the log", "OFF", true, false, false},
		{"OFF and the program moves the log", "OFF; PRAGMA wal_autocheckpoint = 15", true, false, true},
		{"FULL on a disk that ignores a sync", "FULL", true, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDisk(t)
			start, promises := powerHistory(t, d, c.synchronous, c.agentSyncs)
			if c.lies {
				// The disk was honest until the copy existed.
				kept := d.log[:start:start]
				for _, s := range d.log[start:] {
					if s.kind != diskSync {
						kept = append(kept, s)
					}
				}
				for i := range promises {
					promises[i].step = len(kept) + 1 // Nothing is promised.
				}
				d.log = kept
			}
			r := rand.New(rand.NewPCG(*cutSeed, 2))
			schema := readSchema(t, small)
			var cuts, refused, damaged, torn, lost int
			for step := start + i%*cutEvery; step <= len(d.log); step += *cutEvery {
				cuts++
				image := d.cut(t, step, r)
				got, err := surveyAfterCut(t, schema, image)
				vfs.Unregister(image.name)
				if c.unsafe && errors.Is(err, ErrDamaged) {
					refused++
					continue
				}
				if err != nil {
					t.Fatalf("a cut at step %d of %d: %v", step-start, len(d.log)-start, err)
				}
				damaged += got.damaged
				if got.pairs < powerCommits {
					lost++
				}
				if got.torn {
					torn++
				}
				if c.unsafe {
					continue
				}
				promised := int64(0)
				for _, p := range promises {
					if p.step <= step {
						promised = p.n
					}
				}
				if got.torn || got.damaged > 0 || got.shadow > 0 || got.pairs < promised {
					t.Fatalf("a cut at step %d: got %+v, and %d commits were promised", step-start, got, promised)
				}
			}
			t.Logf("%d cuts: %d opened with fewer commits, %d with a gap, %d refused as damaged, %d rows with a wrong checksum", cuts, lost, torn, refused, damaged)
		})
	}
}
