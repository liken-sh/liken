package store

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
)

var (
	blockCuts    = flag.Int("block.cuts", 8, "how many power cuts of each kind lose whole blocks")
	blockCutSeed = flag.Uint64("block.cuts.seed", 1, "the seed of the cuts that lose whole blocks")
)

// lostBlocks says which state each block has after a cut, of those since its last sync. 0 is
// the synced one.
type lostBlocks func(r *rand.Rand, blocks []int64, states func(int64) int) map[int64]int

func eachBlock(lost float64) lostBlocks {
	return func(r *rand.Rand, blocks []int64, states func(int64) int) map[int64]int {
		got := map[int64]int{}
		for _, b := range blocks {
			if got[b] = states(b) - 1; r.Float64() < lost {
				got[b] = r.IntN(states(b))
			}
		}
		return got
	}
}

// aRun loses blocks that are next to each other, as one request to the disk.
func aRun(r *rand.Rand, blocks []int64, states func(int64) int) map[int64]int {
	got := eachBlock(0)(r, blocks, states)
	if len(blocks) > 0 {
		from := r.IntN(len(blocks))
		for _, b := range blocks[from:min(len(blocks), from+1+r.IntN(64))] {
			got[b] = 0
		}
	}
	return got
}

// blocksAfter is the disk after a cut in a kernel that writes its cache in whole blocks, in
// any order. A block is there as it was at one time since its last sync.
func (d *disk) blocksAfter(steps int, r *rand.Rand, lose lostBlocks) map[string][]byte {
	now, durable, dirty := map[string][]byte{}, map[string][]byte{}, map[string]map[int64][][]byte{}
	block := func(data []byte, b int64) []byte {
		if b*blockSize >= int64(len(data)) {
			return nil
		}
		return slices.Clone(data[b*blockSize : min((b+1)*blockSize, int64(len(data)))])
	}
	for _, s := range d.log[:steps] {
		switch s.kind {
		case diskWrite:
			now[s.file] = putAt(now[s.file], s.data, s.at)
			if dirty[s.file] == nil {
				dirty[s.file] = map[int64][][]byte{}
			}
			for b := s.at / blockSize; b*blockSize < s.at+int64(len(s.data)); b++ {
				if dirty[s.file][b] == nil {
					dirty[s.file][b] = [][]byte{block(durable[s.file], b)}
				}
				dirty[s.file][b] = append(dirty[s.file][b], block(now[s.file], b))
			}
		case diskSync:
			durable[s.file], dirty[s.file] = slices.Clone(now[s.file]), nil
		case diskTruncate:
			now[s.file] = now[s.file][:min(int(s.at), len(now[s.file]))]
			durable[s.file], dirty[s.file] = slices.Clone(now[s.file]), nil
		case diskDelete:
			delete(now, s.file)
			delete(durable, s.file)
			delete(dirty, s.file)
		}
	}
	for file, states := range dirty {
		var blocks []int64
		for b := range states {
			blocks = append(blocks, b)
		}
		slices.Sort(blocks)
		got := lose(r, blocks, func(b int64) int { return len(states[b]) })
		for _, b := range blocks {
			if data := states[b][got[b]]; data != nil {
				durable[file] = putAt(durable[file], data, b*blockSize)
			}
		}
	}
	return durable
}

// steadyWrites is a program that writes all the time, and an agent that seals, syncs from
// time to time, and makes checkpoints, so the log has frames of earlier rounds.
func steadyWrites(t *testing.T, d *disk, synchronous string, r *rand.Rand) (start int) {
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
	for n := 1; n <= 200; n++ {
		rows := []int{1, 1, 1, 30}[r.IntN(4)]
		must(t, c, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT 'key' || ((%d + i * 37) %% 700), '%d ' || hex(randomblob(%d)) FROM n WHERE true ON CONFLICT(k) DO UPDATE SET a = excluded.a`, rows, r.IntN(700), n, r.IntN(300)))
		if r.IntN(5) == 0 {
			sealAll(t, s)
		}
		if r.IntN(20) == 0 {
			if err := s.Sync(); err != nil {
				t.Fatal(err)
			}
		}
		if r.IntN(60) == 0 {
			if _, err := s.Checkpoint(0); err != nil {
				t.Fatal(err)
			}
		}
	}
	return start
}

// An ordinary power cut is quiet. What comes back is a gain, and nothing waits for a
// person: no kept log, and no lost record. Three blocks in 515 can look like damage, so a
// long run has a cut now and then that counts as damage.
func TestPowerCutsThatLoseBlocks(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, synchronous := range []string{"NORMAL", "FULL"} {
		for name, lose := range map[string]lostBlocks{"1 block in 20": eachBlock(0.05), "every other block": eachBlock(0.5), "a run of blocks": aRun} {
			t.Run(synchronous+", "+name, func(t *testing.T) {
				r := rand.New(rand.NewPCG(*blockCutSeed, uint64(len(name))))
				d := newDisk(t)
				start := steadyWrites(t, d, synchronous, r)
				reported, kept, lost, notCut := 0, 0, 0, 0
				for range *blockCuts {
					step := start + r.IntN(len(d.log)-start)
					files := map[string]string{}
					for name, data := range d.blocksAfter(step, r, lose) {
						files[FileName+name[len(diskDatabase):]] = string(data)
					}
					dir := writeFiles(t, files)
					s := restarted(t, dir, "boot-2")
					if got := s.Regained(); got != nil {
						if reported++; len(got.Kept) > 0 {
							kept++
						}
						if !got.PowerCut {
							notCut++
						} else if got.Lost > 0 {
							lost++
							t.Logf("a cut at step %d: Open says %+v", step, got)
						}
					}
					if err := errors.Join(s.Check(), s.Close(), os.RemoveAll(dir)); err != nil {
						t.Fatalf("a cut at step %d: %v", step, err)
					}
				}
				if kept > *blockCuts/500 || lost > 0 || notCut > *blockCuts/100 {
					t.Errorf("of %d cuts, %d left a kept log, %d left lost records, and %d count as damage", *blockCuts, kept, lost, notCut)
				}
				t.Logf("%d cuts: %d reports, %d kept logs, %d with lost records, %d not taken for a cut", *blockCuts, reported, kept, lost, notCut)
			})
		}
	}
}
