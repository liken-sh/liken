package store

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Each log has a gap of a power cut. A change in a frame that has whole neighbors is
// damage nevertheless.
func TestDamageIsNoPowerCut(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	r := rand.New(rand.NewPCG(*blockCutSeed, 9))
	d := newDisk(t)
	start := steadyWrites(t, d, "NORMAL", r)
	noise := func(p []byte) {
		for i := range p {
			p[i] = byte(r.Uint32())
		}
	}
	damages := map[string]func(log []byte, contents int64){
		"one bit":          func(log []byte, at int64) { log[at+r.Int64N(testPage)] ^= 1 << r.IntN(8) },
		"a bit of a salt":  func(log []byte, at int64) { log[at-frameHeader+8+r.Int64N(8)] ^= 1 << r.IntN(8) },
		"a sector":         func(log []byte, at int64) { noise(log[(at/512+1+r.Int64N(7))*512:][:512]) },
		"a block":          func(log []byte, at int64) { noise(log[at/blockSize*blockSize:][:blockSize]) },
		"an unread block":  func(log []byte, at int64) { copy(log[at/blockSize*blockSize:], unreadableBlock) },
		"another's sector": func(log []byte, at int64) { copy(log[(at/512+1)*512:][:512], log[walHeader+r.Int64N(4096):]) },
	}
	path := filepath.Join(t.TempDir(), "log")
	isCut := func(log []byte, end int64) bool {
		if err := os.WriteFile(path, log, 0o600); err != nil {
			t.Fatal(err)
		}
		cut, _, err := isPowerCut(path, testPage, end)
		if err != nil {
			t.Fatal(err)
		}
		return cut
	}
	gaps, taken, tried, frames, afterGap := 0, 0, 0, 0, 0
	for gaps < *blockCuts {
		log := d.blocksAfter(start+r.IntN(len(d.log)-start), r, eachBlock(0.05))[diskDatabase+"-wal"]
		if err := os.WriteFile(path, log, 0o600); err != nil {
			t.Fatal(err)
		}
		found, err := readLogFile(path, testPage, -1, &unread{})
		if err != nil {
			t.Fatal(err)
		}
		if found.hiddenWhole == 0 {
			continue
		}
		if gaps++; isCut(log, found.hiddenEnd) {
			taken++
		}
		salts := func(at int64) []byte { return log[at-frameHeader+8:][:8] }
		for _, at := range found.later {
			// A frame that begins in the last 32 bytes of a block can have a block without salts.
			if (at-frameHeader)%blockSize >= blockSize-frameHeader-8 || at < 3*testFrame || at+testFrame >= found.hiddenEnd || !bytes.Equal(salts(at), salts(at-testFrame)) || !bytes.Equal(salts(at), salts(at+testFrame)) {
				continue
			}
			if !isWhole(log, at-testFrame) {
				afterGap++
				continue // Nothing proves the first frame after a gap, see isPowerCut.
			}
			frames++
			for name, damage := range damages {
				bad := bytes.Clone(log)
				if damage(bad, at); bytes.Equal(bad, log) {
					continue
				}
				if tried++; isCut(bad, found.hiddenEnd) {
					t.Errorf("%s at %d is taken for a power cut", name, at)
				}
			}
			break
		}
	}
	t.Logf("%d of %d gaps are taken for those of a power cut, and none of %d damages in %d frames; %d frames were right after a gap", taken, gaps, tried, frames, afterGap)
	if frames < gaps*9/10 || afterGap > max(3, frames/10) {
		t.Errorf("%d of %d logs had a damaged frame, and %d frames were left out, so this tests too little", frames, gaps, afterGap)
	}
}

// isWhole is whether the frame with the contents at this place fits the one before it.
func isWhole(log []byte, at int64) bool {
	sum, frame := sumAt(log[at-testFrame-frameHeader+16:]), log[at-frameHeader:][:testFrame]
	sum.frame(frame)
	return sum.is(frame[16:])
}

// A frame is 24 bytes longer than a block, so some blocks have no salts, and nothing says
// whether somebody wrote one. The other gaps of the log decide.
func TestAGapInABlockWithoutSalts(t *testing.T) {
	t.Parallel()
	if testFrame <= blockSize {
		t.Skip("each block has the salts of a frame")
	}
	oneGoroutine(t)
	dir := t.TempDir()
	openStore(t, dir, small)
	must(t, program(t, dir), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 400) INSERT INTO t SELECT i, hex(randomblob(1500)) FROM n;
		INSERT INTO t VALUES ('last', 'x')`)
	whole := []byte(contents(t, dir)[FileName+"-wal"])
	number := int64(0)
	for frameAt(number)%blockSize != blockSize-32 {
		number++
	}
	without := frameAt(number)/blockSize*blockSize + blockSize
	for name, c := range map[string]struct {
		other string
		want  bool
		sure  bool
	}{"no other gap": {"", false, false}, "a gap of a power cut": {"zeros", true, true}, "damage": {"damage", false, true}} {
		t.Run(name, func(t *testing.T) {
			log := bytes.Clone(whole)
			for i := range log[without : without+blockSize] {
				log[without+int64(i)] ^= 0x55
			}
			switch c.other {
			case "zeros":
				clear(log[50*blockSize:][:blockSize])
			case "damage":
				log[50*blockSize+2000] ^= 1
			}
			path := filepath.Join(t.TempDir(), "log")
			if err := os.WriteFile(path, log, 0o600); err != nil {
				t.Fatal(err)
			}
			if got, unsure, err := isPowerCut(path, testPage, int64(len(log))); err != nil || got != c.want || unsure == c.sure {
				t.Errorf("a power cut is %t, unsure %t, with the error %v, want %t and %t", got, unsure, err, c.want, !c.sure)
			}
		})
	}
}

// hasNoSalts is whether no frame has its salts whole in a block.
func hasNoSalts(block int64) bool {
	for number := int64(0); frameAt(number) < (block+1)*blockSize; number++ {
		if at := frameAt(number) + 8; at >= block*blockSize && at+8 <= (block+1)*blockSize {
			return false
		}
	}
	return true
}

// The disk is healthy, and a power cut loses one block of a commit that nobody synced. The
// block has a part of an earlier round of the log then, and no salts that could say so. The
// agent had given the rows of the commit their checksums, but no part of a commit may come back.
func TestAPowerCutThatLosesABlockWithoutSalts(t *testing.T) {
	t.Parallel()
	if testFrame <= blockSize {
		t.Skip("each block has the salts of a frame")
	}
	oneGoroutine(t)
	// The block is in another place of the commit with each part.
	sizes, parts := []int{2, 5, 40}, []int{0, 2, 5}
	if *cutEvery == 1 {
		sizes, parts = []int{2, 3, 5, 10, 40}, []int{0, 1, 2, 3, 4, 5}
	}
	for _, rows := range sizes {
		for _, part := range parts {
			t.Run(fmt.Sprintf("%d rows, place %d", rows, part), func(t *testing.T) {
				d := newDisk(t)
				s, err := open(t.Context(), Options{Schema: readSchema(t, small), BootID: testBoot}, diskFiles{d})
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				p, err := openProgram(diskFiles{d}.name())
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				must(t, p, `PRAGMA synchronous = NORMAL`)
				insert := func(name string, rows int) {
					must(t, p, fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT '%s ' || i, hex(randomblob(1500)) FROM n`, rows, name))
				}
				log := func() (end int64) {
					for _, step := range slices.Backward(d.log) {
						if step.file == diskDatabase+"-wal" && step.kind == diskWrite {
							return step.at + int64(len(step.data))
						}
					}
					return 0
				}
				insert("old", 600)
				sealAll(t, s)
				if _, err := s.Checkpoint(0); err != nil {
					t.Fatal(err)
				}
				lost := int64(1)
				for !hasNoSalts(lost) {
					lost++
				}
				// A commit of one row has 8 frames, and each other row has one more. The seal
				// after them has 8 too.
				before := int64(16 + part*(rows-2)/5)
				for i := 0; i == 0 || log() < lost*blockSize-before*testFrame; i++ {
					insert(fmt.Sprint("before ", i), 1)
				}
				sealAll(t, s)
				if err := s.Sync(); err != nil {
					t.Fatal(err)
				}
				from := log()
				insert("commit", rows)
				to := log()
				sealAll(t, s)
				insert("after", 1)
				if from >= (lost+1)*blockSize || to <= lost*blockSize {
					t.Fatalf("the commit is from %d to %d, and the block %d is not in it", from, to, lost)
				}
				files := map[string]string{}
				for name, data := range d.blocksAfter(len(d.log), nil, func(_ *rand.Rand, blocks []int64, states func(int64) int) map[int64]int {
					got := eachBlock(0)(rand.New(rand.NewPCG(1, 1)), blocks, states)
					if _, dirty := got[lost]; dirty {
						got[lost] = 0
					}
					return got
				}) {
					files[FileName+name[len(diskDatabase):]] = string(data)
				}
				if block := []byte(files[FileName+"-wal"][lost*blockSize:][:blockSize]); isZero(block) {
					t.Fatal("the lost block has zeros, so this tests nothing")
				}
				dir := writeFiles(t, files)
				again := restarted(t, dir, "boot-2")
				got := again.Regained()
				if n := count(t, program(t, dir), `SELECT count(*) FROM t WHERE k LIKE 'commit %'`); n != 0 {
					t.Errorf("%d of the %d rows of the commit are back, and Open says %+v", n, rows, got)
				}
				if got == nil || got.PowerCut || got.LeftOut == 0 || len(got.Kept) != 1 {
					t.Errorf("Open says %+v", got)
				}
			})
		}
	}
}
