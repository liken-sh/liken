package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"

	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
)

// later is a copy whose log has ten edits, and a damaged frame in the first of them.
type later struct {
	dir   string
	files map[string]string
	first string // the directory where the copy was before
}

func laterCopy(t *testing.T, sealed bool, edit string, more ...string) later {
	t.Helper()
	dir := t.TempDir()
	s := opened(t, dir)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('old', 'x')`)
	sealAll(t, s)
	must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
	must(t, p, `INSERT INTO t VALUES ('first', 'x')`)
	for i := range 10 {
		must(t, p, fmt.Sprintf(edit, i))
	}
	if sealed {
		sealAll(t, s)
	}
	for _, sql := range more {
		must(t, p, sql)
	}
	files := contents(t, dir)
	delete(files, FileName+"-shm") // The machine restarts.
	if err := errors.Join(p.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	first := dir
	dir = writeFiles(t, files)
	breakLog(t, dir, frameAt(hurt)+100)
	return later{dir, contents(t, dir), first}
}

const insertEdit = `INSERT INTO t VALUES ('edit %d', 'x')`

func restarted(t *testing.T, dir, boot string) *Store {
	t.Helper()
	return restartedWith(t, dir, boot, small)
}

// restartedWith gives a store that a test can close before its end.
func restartedWith(t *testing.T, dir, boot, schema string) *Store {
	t.Helper()
	s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, schema), BootID: boot})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func wantNoLaterLog(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if name := e.Name(); name != FileName && name != FileName+"-wal" && name != FileName+"-shm" {
			t.Errorf("Open left the file %s", name)
		}
	}
}

// wantKept is for a log that can be the only place of an edit.
// wantSettled is for a log whose edits are back.
func wantSettled(t *testing.T, s *Store, dir string) {
	t.Helper()
	if err := s.Settled(); err != nil {
		t.Error(err)
	}
	wantNoLaterLog(t, dir)
}

func wantKept(t *testing.T, dir string, kept []string, edit string) {
	t.Helper()
	if len(kept) != 1 || filepath.Dir(kept[0]) != dir {
		t.Fatalf("Open names the logs %v, want one in %s", kept, dir)
	}
	if log, err := os.ReadFile(kept[0]); err != nil || !strings.Contains(string(log), edit) {
		t.Errorf("the log without %q is there, with the error %v", edit, err)
	}
}

// The ten edits are after a damaged frame, and SQLite stops there. The program empties
// the log at once, so nothing but Open can bring them back.
func TestOpenBringsBackTheCommitsAfterADamagedFrame(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name                 string
		sealed               bool
		boot, edit, want     string
		rows, doubtful, lost int
	}{
		{"inserts with a checksum", true, "boot-2", insertEdit, `SELECT count(*) FROM t WHERE k LIKE 'edit%'`, 11, 0, 0},
		{"inserts without a checksum", false, "boot-2", insertEdit, `SELECT count(*) FROM t WHERE k LIKE 'edit%'`, 0, 11, 0},
		{"updates with a checksum", true, "boot-2", `UPDATE t SET a = 'edit %d' WHERE k = 'old'`, `SELECT 10 * count(*) FROM t WHERE a = 'edit 9'`, 2, 0, 0},
		{"updates without a checksum", false, "boot-2", `UPDATE t SET a = 'edit %d' WHERE k = 'old'`, `SELECT 10 * count(*) FROM liken_lost WHERE contents LIKE '%edit 9%'`, 0, 2, 1},
		{"a crash of the agent alone", true, testBoot, insertEdit, `SELECT count(*) FROM t WHERE k LIKE 'edit%'`, 11, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := laterCopy(t, c.sealed, c.edit)
			o := Options{Dir: l.dir, Schema: readSchema(t, small), BootID: c.boot}
			if !c.sealed {
				o.Recorded = 12 // Otherwise nothing proves these edits.
			}
			s, err := Open(t.Context(), o)
			if err != nil {
				t.Fatal(err)
			}
			p := program(t, l.dir)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('new', 'x')`)
			if n := count(t, p, c.want); n != 10 {
				t.Errorf("%d of 10 edits are back", n)
			}
			got := s.Regained()
			if got == nil || got.Rows != c.rows || got.Doubtful != c.doubtful || got.Lost != c.lost || got.Unfinished {
				t.Errorf("Open says %+v, want %d rows, %d doubtful ones, and %d lost records", got, c.rows, c.doubtful, c.lost)
			}
			if !s.HasNewSite() {
				t.Error("the copy kept its site, and gives the numbers of the lost commits to other edits")
			}
			wantSettled(t, s, l.dir)
			if err := errors.Join(p.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			if again := restarted(t, l.dir, "boot-3").Regained(); again != nil {
				t.Errorf("the next start says %+v again", again)
			}
		})
	}
}

// Only the agent ended, and the file is the same one. The copy gets a new site anyway,
// because the old one would give the numbers of the lost commits to other edits.
func TestLaterCommitsAlwaysGiveANewSite(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	l := laterCopy(t, true, insertEdit)
	for name, data := range l.files {
		if err := os.WriteFile(filepath.Join(l.first, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(l.first, FileName+"-shm")); err != nil {
		t.Fatal(err)
	}
	if s := restarted(t, l.first, testBoot); !s.HasNewSite() || s.Regained() == nil {
		t.Errorf("a new site is %t, and Open says %+v", s.HasNewSite(), s.Regained())
	}
}

// The disk gives zeros for the start of the log, with the header and whole frames.
func TestALogThatStartsWithZeros(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for frames := range int64(6) {
		l := laterCopy(t, false, insertEdit)
		log := []byte(l.files[FileName+"-wal"])
		clear(log[:frameAt(frames)])
		l.files[FileName+"-wal"] = string(log)
		if got := restarted(t, writeFiles(t, l.files), testBoot).Regained(); got == nil || got.LeftOut < 9 || len(got.Kept) != 1 {
			t.Errorf("without %d frames, Open says %+v", frames, got)
		}
	}
}

// Each page of one tree is damaged in the later commits. An edit without its version comes
// back as doubtful. One without its contents is counted, also when two tables have the
// same form and nothing says which of them the version is of.
func TestLaterCommitsWithoutOneTree(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	const twin = small + `; CREATE TABLE u (k TEXT NOT NULL PRIMARY KEY, a TEXT)`
	for _, c := range []struct{ name, tree, schema string }{
		{"no versions", "liken_sync_t", small},
		{"no contents", "t", small},
		{"no contents, and two tables", "t", twin},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := restartedWith(t, dir, testBoot, c.schema)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('first', 'x')`)
			for i := range 30 {
				must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('edit %d', hex(zeroblob(30)))`, i))
			}
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			root := int64(count(t, p, `SELECT rootpage FROM sqlite_schema WHERE name = '`+c.tree+`'`))
			pages := append(leaves([]byte(contents(t, dir)[FileName]), root), root) // It was a leaf at first.
			if err := errors.Join(p.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			log := []byte(files[FileName+"-wal"])
			end := int64(bytes.Index(log, []byte("edit 0"))) - testPage
			for at := frameAt(0); at < int64(len(log)); at += testFrame {
				if at > end && slices.Contains(pages, int64(binary.BigEndian.Uint32(log[at:]))) {
					log[at+frameHeader+testPage*7/8] ^= 1
				}
			}
			files[FileName+"-wal"] = string(log)
			dir = writeFiles(t, files)
			s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, c.schema), BootID: "boot-2", Recorded: 31})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			got := s.Regained()
			if got == nil {
				t.Fatal("Open says nothing")
			}
			back := int(count(t, program(t, dir), `SELECT count(*) FROM t WHERE k LIKE 'edit%'`))
			uncounted := 0
			if testPage < DefaultPageSize {
				uncounted = 5 // LeftOut says at least how many there were.
			}
			if c.tree == "t" && got.LeftOut < 30-back-uncounted || c.tree != "t" && (back < 30 || got.Doubtful < 25) {
				t.Errorf("%d of 30 edits are back, and Open says %+v", back, got)
			}
		})
	}
}

// The agent compares the number that it recorded with the one that the file has. The
// rows of the later commits get new numbers, and with them the copy can reach the
// recorded one again although edits are missing. So FoundCounter is from before them.
func TestOpenTellsTheCounterThatTheFileHad(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, place := range map[string]func(size int64) int64{
		"damage in an early commit": func(int64) int64 { return frameAt(hurt) + 100 },
		"damage in the last commit": func(size int64) int64 { return size - 2*testFrame + 100 },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := opened(t, dir)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('old', 'x')`)
			sealAll(t, s)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			for i := range 10 {
				must(t, p, fmt.Sprintf(insertEdit, i))
				sealAll(t, s)
			}
			must(t, p, `INSERT INTO t VALUES ('last', 'x')`)
			state, err := s.state()
			if err != nil {
				t.Fatal(err)
			}
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			whole := writeFiles(t, files)
			breakLog(t, dir, place(int64(len(files[FileName+"-wal"]))))
			files = contents(t, dir)
			delete(files, FileName+"-shm")
			damaged := writeFiles(t, files)
			for dir, wantLost := range map[string]bool{whole: false, damaged: true} {
				s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: "boot-2", Recorded: state.Seq})
				if err != nil {
					t.Fatal(err)
				}
				if found := s.FoundCounter(); found < state.Seq != wantLost {
					t.Errorf("the file had %d, and the agent recorded %d, but want a lower one is %t", found, state.Seq, wantLost)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// The power fails, and one block has only zeros. When the agent had recorded more edits
// than the file has, or another node had confirmed more, some of them were synced, so it
// was no power cut.
func TestOnlyUnsyncedEditsAreLostInAPowerCut(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, c := range map[string]struct {
		recorded, held int64
		want           bool
	}{
		"nobody had them":         {0, 0, true},
		"the older ones are here": {1, 1, true},
		"the agent recorded them": {12, 0, false},
		"another node has them":   {0, 12, false},
	} {
		t.Run(name, func(t *testing.T) {
			l := laterCopy(t, false, `UPDATE t SET a = 'edit %d' WHERE k = 'old'`, fmt.Sprint(`UPDATE liken_state SET held_through = `, c.held))
			log := []byte(l.files[FileName+"-wal"])
			clear(log[frameAt(hurt)/blockSize*blockSize:][:2*blockSize]) // with the damage of laterCopy
			l.files[FileName+"-wal"] = string(log)
			s, err := Open(t.Context(), Options{Dir: writeFiles(t, l.files), Schema: readSchema(t, small), BootID: "boot-2", Recorded: c.recorded})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			got := s.Regained()
			if got == nil || got.PowerCut != c.want || got.Lost == 0 != c.want || got.LeftOut > 0 != c.want {
				t.Errorf("Open says %+v, and the file had %d edits", got, s.FoundCounter())
			}
		})
	}
}

var laterEvery = flag.Int("later.every", 7, "end Open at one step, or damage one frame, in this many")

// Every write and every sync of Open fails in turn, as a full disk or a crash can do it.
// The next Open goes on, and has the edits.
func TestAnOpenThatEndsEarlyKeepsTheLaterCommits(t *testing.T) {
	oneGoroutine(t)
	for fails := 1; ; fails += *laterEvery {
		l := laterCopy(t, true, insertEdit)
		steps := 0
		end := FailIO(func(op, path string, _ int64) bool {
			if op == "read" || filepath.Dir(path) != l.dir {
				return false
			}
			steps++
			return steps >= fails
		})
		s, err := Open(t.Context(), Options{Dir: l.dir, Schema: readSchema(t, small), BootID: "boot-2"})
		end()
		if err == nil { // Those were all the steps.
			if steps >= fails {
				t.Errorf("no error, when step %d fails", fails)
			}
			s.Close()
			if fails < 10 {
				t.Errorf("Open had %d steps only", steps)
			}
			return
		}
		if errors.Is(err, ErrLogNotKept) && contents(t, l.dir)[FileName+"-wal"] != l.files[FileName+"-wal"] {
			t.Errorf("step %d gave the error %v, and the log changed", fails, err)
		}
		s = restarted(t, l.dir, "boot-3")
		if n := count(t, program(t, l.dir), `SELECT count(*) FROM t WHERE k LIKE 'edit%'`); n != 10 {
			t.Errorf("%d of 10 edits are back after an error at step %d: %v", n, fails, err)
		}
		wantSettled(t, s, l.dir)
	}
}

// The disk is full. Open changes nothing then, because its first commit would go over the
// later ones.
func TestALogThatCannotBeKept(t *testing.T) {
	oneGoroutine(t)
	l := laterCopy(t, true, insertEdit)
	end := FailIO(func(op, path string, _ int64) bool { return op == "write" && strings.HasSuffix(path, "-copying") })
	_, err := Open(t.Context(), Options{Dir: l.dir, Schema: readSchema(t, small), BootID: "boot-2"})
	end()
	if !errors.Is(err, ErrLogNotKept) {
		t.Errorf("Open gave the error %v", err)
	}
	now := contents(t, l.dir)
	if now[FileName] != l.files[FileName] || now[FileName+"-wal"] != l.files[FileName+"-wal"] {
		t.Error("Open changed the files")
	}
	wantNoLaterLog(t, l.dir)
}

// The plugin can open the file before the agent. Its connection reads the log up to the
// damage, and keeps the shared memory in use.
func TestAConnectionBeforeOpen(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	l := laterCopy(t, true, insertEdit)
	first := program(t, l.dir)
	if n := count(t, first, `SELECT count(*) FROM t WHERE k LIKE 'edit%'`); n != 0 {
		t.Fatalf("it sees %d edits, so this tests nothing", n)
	}
	s := restarted(t, l.dir, "boot-2")
	must(t, first, `INSERT INTO t VALUES ('new', 'x')`)
	if n := count(t, first, `SELECT count(*) FROM t`); n != 13 || s.Regained() == nil {
		t.Errorf("it sees %d rows, want 13, and Open says %+v", n, s.Regained())
	}
}

// A connection that opened the file before the damage knows every frame, so nothing is
// lost.
func TestDamageUnderAnOpenFile(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := opened(t, dir)
	p := program(t, dir)
	for i := range 10 {
		must(t, p, fmt.Sprintf(insertEdit, i))
	}
	breakLog(t, dir, frameAt(hurt)+100)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), Options{Dir: dir, BootID: testBoot})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n := count(t, p, `SELECT count(*) FROM t`); n != 10 || s.Regained() != nil || s.HasNewSite() {
		t.Errorf("%d of 10 edits are there, Open says %+v, and a new site is %t", n, s.Regained(), s.HasNewSite())
	}
	wantNoLaterLog(t, dir)
}

// Nothing of these is a commit that somebody could miss.
func TestOpenSaysNothingWithoutALaterCommit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, change := range map[string]func(t *testing.T, p *sqlite3.Conn, dir string, files map[string]string){
		"a cut in the last commit": func(t *testing.T, p *sqlite3.Conn, dir string, files map[string]string) {
			files[FileName+"-wal"] = files[FileName+"-wal"][:len(files[FileName+"-wal"])-100]
		},
		"a damaged frame in the last commit": func(t *testing.T, p *sqlite3.Conn, dir string, files map[string]string) {
			log := []byte(files[FileName+"-wal"])
			log[int64(len(log))-2*testFrame+100] ^= 1
			files[FileName+"-wal"] = string(log)
		},
		"a transaction without its end": func(t *testing.T, p *sqlite3.Conn, dir string, files map[string]string) {
			must(t, p, `PRAGMA cache_size = 5; BEGIN; WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000) INSERT INTO t SELECT 'unfinished' || i, hex(randomblob(100)) FROM n`)
			log := []byte(contents(t, dir)[FileName+"-wal"])
			if int64(len(log)) < int64(len(files[FileName+"-wal"]))+20*testFrame {
				t.Fatal("the log has no frame of the transaction")
			}
			log[int64(len(files[FileName+"-wal"]))+3*testFrame+100] ^= 1
			files[FileName+"-wal"] = string(log)
		},
		"an earlier round of the log": func(t *testing.T, p *sqlite3.Conn, dir string, files map[string]string) {
			must(t, p, `PRAGMA wal_checkpoint(RESTART); INSERT INTO t VALUES ('after', 'x')`)
			now := contents(t, dir)
			log := []byte(now[FileName+"-wal"])
			log[frameAt(1)+100] ^= 1
			files[FileName], files[FileName+"-wal"] = now[FileName], string(log)
		},
		"a damaged header of a log that starts again": func(t *testing.T, p *sqlite3.Conn, dir string, files map[string]string) {
			must(t, p, `PRAGMA wal_checkpoint(RESTART)`)
			log := []byte(files[FileName+"-wal"])
			log[20] ^= 1
			files[FileName], files[FileName+"-wal"] = contents(t, dir)[FileName], string(log)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := opened(t, dir)
			p := program(t, dir)
			for i := range 10 {
				must(t, p, fmt.Sprintf(insertEdit, i))
			}
			sealAll(t, s)
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			change(t, p, dir, files)
			dir = writeFiles(t, files)
			s = restarted(t, dir, "boot-2")
			if got := s.Regained(); got != nil {
				t.Errorf("Open says %+v", got)
			}
			if n := count(t, program(t, dir), `SELECT count(*) FROM t WHERE k LIKE 'edit%'`); n < 9 {
				t.Errorf("%d of 10 edits are there", n)
			}
			if n := count(t, program(t, dir), `SELECT count(*) FROM liken_lost`); n != 0 {
				t.Errorf("liken_lost has %d records", n)
			}
			wantNoLaterLog(t, dir)
		})
	}
}

// The power fails, and the disk has any part of what nobody synced. When a commit
// without a sync comes back from after a gap, Open says so, and it has only what the
// program wrote. With a sync at each commit, only rows of the last one can come back. A tear
// inside a block can make that commit look like one of a killed process, and Open counts it.
func TestPowerCutsOnTheLaterCommits(t *testing.T) {
	t.Parallel()
	for i, synchronous := range []string{"FULL", "NORMAL"} {
		t.Run(synchronous, func(t *testing.T) {
			d := newDisk(t)
			start, _ := powerHistory(t, d, synchronous, false)
			r := rand.New(rand.NewPCG(*cutSeed, 3))
			cuts, gains, kept := 0, 0, 0
			for step := start + i%*cutEvery; step <= len(d.log); step += *cutEvery {
				image := d.cut(t, step, r)
				vfs.Unregister(image.name)
				files := map[string]string{}
				for name, data := range image.files {
					files[strings.Replace(name, diskDatabase, FileName, 1)] = string(data)
				}
				dir := writeFiles(t, files)
				s := restarted(t, dir, "boot-2")
				p := program(t, dir)
				if got := s.Regained(); got != nil {
					if gains++; synchronous == "FULL" && got.LeftOut > got.NotShown || got.Unfinished || got.Rows+got.Doubtful+got.LeftOut == 0 {
						t.Errorf("a cut at step %d: Open says %+v", step-start, got)
					}
				}
				const wrong = ` WHERE substr(k, 1, 1) = 'a' AND a <> substr(k, 2) OR substr(k, 1, 1) = 'b' AND length(a) <> 2 * (substr(k, 2) * 37 % 900)`
				if n := count(t, p, `SELECT count(*) FROM t`+wrong); n != 0 {
					t.Errorf("a cut at step %d: %d rows have contents that nobody wrote", step-start, n)
				}
				if n := count(t, p, `SELECT count(*) FROM liken_lost`); n != 0 {
					t.Errorf("a cut at step %d: liken_lost has %d records, and Open says %+v", step-start, n, s.Regained())
				}
				if got := s.Regained(); got != nil && got.Kept != nil {
					kept++
					wantKept(t, dir, got.Kept, "")
				} else {
					wantSettled(t, s, dir)
				}
				if err := errors.Join(p.Close(), s.Close()); err != nil {
					t.Fatal(err)
				}
				cuts++
			}
			t.Logf("%d cuts, after %d of them Open found commits, and after %d it kept the log", cuts, gains, kept)
		})
	}
}

var laterSeeds = flag.Int("later.seeds", 6, "how many random logs Open reads")

// A block of the log has noise at a random place. Open has every edit that a salvage of
// the same files finds.
func TestOpenFindsWhatASalvageFinds(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	regained := 0
	for seed := range *laterSeeds {
		r := rand.New(rand.NewPCG(uint64(seed), 11))
		dir := t.TempDir()
		s := opened(t, dir)
		p := program(t, dir)
		for n := range 60 {
			must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('key%d', '%d') ON CONFLICT(k) DO UPDATE SET a = excluded.a`, r.IntN(40), n))
			switch r.IntN(20) {
			case 0:
				sealAll(t, s)
			case 1:
				if _, err := s.Checkpoint(0); err != nil {
					t.Fatal(err)
				}
			}
		}
		files := contents(t, dir)
		delete(files, FileName+"-shm")
		if err := errors.Join(p.Close(), s.Close()); err != nil {
			t.Fatal(err)
		}
		log := []byte(files[FileName+"-wal"])
		block := r.IntN(len(log)/blockSize) * blockSize
		for i := range blockSize {
			log[block+i] = byte(r.Uint32())
		}
		files[FileName+"-wal"] = string(log)

		into := t.TempDir()
		if _, err := Salvage(t.Context(), writeFiles(t, files), openStore(t, into, small)); err != nil {
			t.Fatal(err)
		}
		dir = writeFiles(t, files)
		s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: "boot-2", Recorded: 60})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if s.Regained() != nil {
			regained++
		}
		p = program(t, dir)
		must(t, p, fmt.Sprintf(`ATTACH '%s' AS salvaged`, filepath.Join(into, FileName)))
		if n := count(t, p, `SELECT count(*) FROM salvaged.t AS o WHERE NOT EXISTS (SELECT 1 FROM main.t WHERE k = o.k AND CAST(a AS INTEGER) >= CAST(o.a AS INTEGER))
			AND NOT EXISTS (SELECT 1 FROM main.liken_lost WHERE key = json_array(o.k) AND contents = json_object('a', o.a))`); n != 0 {
			t.Errorf("seed %d, and a bad block at %d of %d: Open does not have %d edits of the salvage, and says %+v", seed, block, len(log), n, s.Regained())
		}
		if got := s.Regained(); got == nil || got.LeftOut == 0 {
			wantSettled(t, s, dir)
		} else if got.Kept != nil {
			wantKept(t, dir, got.Kept, "")
		}
	}
	if regained < *laterSeeds/2 {
		t.Errorf("Open found later commits in %d of %d logs, so this tests little", regained, *laterSeeds)
	}
}

// Open kept the log and did not come further, and then the database is found damaged.
// The copy of the damaged files has that log too, and a salvage reads it.
func TestALaterLogInADamagedCopy(t *testing.T) {
	oneGoroutine(t)
	l := laterCopy(t, true, insertEdit)
	end := FailIO(func(op, path string, _ int64) bool {
		return op == "write" && path == filepath.Join(l.dir, FileName+"-wal")
	})
	_, err := Open(t.Context(), Options{Dir: l.dir, Schema: readSchema(t, small), BootID: "boot-2"})
	end()
	if err == nil {
		t.Fatal("Open gave no error")
	}
	if err := os.Truncate(filepath.Join(l.dir, FileName+"-wal"), 0); err != nil {
		t.Fatal(err)
	}
	size, err := Look(l.dir)
	if err != nil || size.Log < int64(len(l.files[FileName+"-wal"])) {
		t.Errorf("Look says %+v and the error %v, without the log that Open kept", size, err)
	}
	aside, into := t.TempDir(), t.TempDir()
	a, err := SetAside(t.Context(), l.dir, aside)
	if err != nil {
		t.Fatal(err)
	}
	if err := Refill(t.Context(), l.dir, "boot-2", openStore(t, t.TempDir(), small), a); err != nil {
		t.Fatal(err)
	}
	wantNoLaterLog(t, l.dir)
	found, err := Salvage(t.Context(), aside, openStore(t, into, small))
	if n := count(t, program(t, into), `SELECT count(*) FROM t WHERE k LIKE 'edit%'`); n != 10 || err != nil || found.ContentsKnown {
		t.Errorf("%d of 10 edits are back, with %+v and the error %v", n, found, err)
	}
	a, examined, err := Examine(t.Context(), aside)
	if err := errors.Join(err, a.Close()); err != nil || examined.Rows != found.Rows || examined.ContentsKnown {
		t.Errorf("Examine says %+v and the error %v, want %d rows", examined, err, found.Rows)
	}
}

// The disk does not give a block of the log. After the damaged frame, Open takes the
// other ones. Before it, SQLite has an error, and nothing changes.
func TestABadBlockAndADamagedFrame(t *testing.T) {
	oneGoroutine(t)
	for _, c := range []struct {
		name  string
		block int64
		opens bool
		edits int64
	}{{"after the damaged frame", 24, true, 10}, {"right after it", 4, true, 10}, {"before it", 1, false, 0}} {
		t.Run(c.name, func(t *testing.T) {
			if damaged := frameAt(hurt) / blockSize; !c.opens && c.block > damaged {
				t.Skip("with small pages, the damaged frame is in the first block")
			}
			l := laterCopy(t, true, insertEdit)
			written := false // The disk then has another sector.
			end := FailIO(func(op, path string, at int64) bool {
				here := path == filepath.Join(l.dir, FileName+"-wal") && at == c.block*blockSize
				written = written || here && op == "write"
				return here && op == "read" && !written
			})
			s, err := Open(t.Context(), Options{Dir: l.dir, Schema: readSchema(t, small), BootID: "boot-2"})
			end()
			if opens := err == nil; opens != c.opens {
				t.Fatalf("Open gave the error %v", err)
			}
			if !c.opens {
				if contents(t, l.dir)[FileName+"-wal"] != l.files[FileName+"-wal"] {
					t.Error("the log changed")
				}
				wantNoLaterLog(t, l.dir)
				return
			}
			defer s.Close()
			if n := count(t, program(t, l.dir), `SELECT count(*) FROM t WHERE k LIKE 'edit%'`); n != c.edits {
				t.Errorf("%d edits are back, want %d: %+v", n, c.edits, s.Regained())
			}
		})
	}
}

// The damaged frame has the page above the leaves, from a commit that split a leaf. The
// next edits are on the new leaf, which no page leads to, and they have no checksum. The
// contents show their table only when no other table has as many columns.
func TestLaterCommitsOnANewLeaf(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, c := range map[string]struct {
		schema string
		want   bool
	}{
		"one table":                        {small, true},
		"another table with other rows":    {small + `; CREATE TABLE u(k TEXT NOT NULL PRIMARY KEY, a TEXT, b TEXT)`, true},
		"another table with the same form": {small + `; CREATE TABLE u(k TEXT NOT NULL PRIMARY KEY, a TEXT)`, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, c.schema)
			p := program(t, dir)
			must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 500) INSERT INTO t SELECT 'old' || i, hex(randomblob(50)) FROM n`)
			sealAll(t, s)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			root := uint32(count(t, p, `SELECT rootpage FROM sqlite_schema WHERE name = 't'`))
			split := int64(-1)
			for n := 0; split < 0; n++ {
				must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('early%d', hex(randomblob(50)))`, n))
				log := contents(t, dir)[FileName+"-wal"]
				for at := frameAt(0); at < int64(len(log)); at += testFrame {
					if binary.BigEndian.Uint32([]byte(log[at:])) == root {
						split = at
					}
				}
			}
			for i := range 5 {
				must(t, p, fmt.Sprintf(insertEdit, i))
			}
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			dir = writeFiles(t, files)
			breakLog(t, dir, split+100)
			s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, c.schema), BootID: "boot-2", Recorded: 10_000})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			got := s.Regained()
			if got == nil {
				t.Fatal("Open says nothing")
			}
			n := count(t, program(t, dir), `SELECT count(*) FROM t WHERE k LIKE 'edit%'`)
			if n := count(t, program(t, dir), `SELECT count(*) FROM liken_lost`); n != 0 {
				t.Errorf("%d rows of a leaf went to a table that they are perhaps not of", n)
			}
			if c.want {
				if n != 5 || got.Kept != nil {
					t.Errorf("%d of 5 edits are back, and Open says %+v", n, got)
				}
				wantSettled(t, s, dir)
				return
			}
			if int(n)+got.LeftOut < 5 {
				t.Errorf("%d of 5 edits are back, and Open says %+v", n, got)
			}
			wantKept(t, dir, got.Kept, "edit 4")
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			// Nobody moved it.
			again := restartedWith(t, dir, "boot-3", c.schema)
			if now := again.Regained(); now == nil || !slices.Equal(now.Kept, got.Kept) || now.Rows != 0 {
				t.Errorf("the next Open says %+v, want the same log", now)
			}
			if err := errors.Join(again.Close(), os.Rename(got.Kept[0], filepath.Join(t.TempDir(), "log"))); err != nil {
				t.Fatal(err)
			}
			if now := restartedWith(t, dir, "boot-4", c.schema).Regained(); now != nil {
				t.Errorf("without the log, Open says %+v", now)
			}
		})
	}
}

// Some frames of the log are damaged. Each commit whose own frames are whole is
// accounted for: its edit is in the table, or replaced by a later one there, or in
// liken_lost, or in the number of those that did not come back.
func TestEveryWholeCommitIsAccountedFor(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, schema := range []string{small, small + ` WITHOUT ROWID`} {
		for seed := range *laterSeeds {
			r := rand.New(rand.NewPCG(uint64(seed), 13))
			dir := t.TempDir()
			s := openStore(t, dir, schema)
			p := program(t, dir)
			must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 150) INSERT INTO t SELECT 'key' || i, '0' || hex(randomblob(150)) FROM n`)
			sealAll(t, s)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
			type commit struct {
				key, value string
				start, end int64
			}
			var commits []commit
			size := func() int64 { return int64(len(contents(t, dir)[FileName+"-wal"])) }
			for n := range 60 {
				c := commit{key: fmt.Sprintf("key%d", r.IntN(400)), value: fmt.Sprintf("%03d%0300d", n+1, 0), start: size()}
				must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('%s', '%s') ON CONFLICT(k) DO UPDATE SET a = excluded.a`, c.key, c.value))
				c.end = size()
				if commits = append(commits, c); r.IntN(15) == 0 {
					sealAll(t, s)
				}
			}
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			dir = writeFiles(t, files)
			var broken []int64
			for range 1 + r.IntN(3) {
				at := frameAt(r.Int64N(int64(len(files[FileName+"-wal"])) / testFrame))
				breakLog(t, dir, at+100)
				broken = append(broken, at)
			}
			s = openStore(t, dir, schema)
			p = program(t, dir)
			missing := map[string]bool{} // LeftOut counts rows
			for _, c := range commits {
				if slices.ContainsFunc(broken, func(at int64) bool { return c.start <= at && at < c.end }) {
					continue
				}
				if count(t, p, fmt.Sprintf(`SELECT (SELECT count(*) FROM t WHERE k = '%s' AND a >= '%s') + (SELECT count(*) FROM liken_lost WHERE key = json_array('%s') AND json_extract(contents, '$.a') >= '%s')`, c.key, c.value, c.key, c.value)) == 0 {
					missing[c.key] = true
				}
			}
			if n := count(t, p, `SELECT count(*) FROM t WHERE a NOT LIKE '0%' OR length(a) NOT IN (301, 303)`); n != 0 {
				t.Errorf("seed %d: %d rows have contents that nobody wrote", seed, n)
			}
			got := s.Regained()
			if left := 0; len(missing) > 0 {
				if got != nil {
					left = got.LeftOut
				}
				if left < len(missing) {
					t.Errorf("seed %d, damaged frames at %d of %d: the edits of %d rows are missing, and Open says %+v", seed, broken, len(files[FileName+"-wal"]), len(missing), got)
				}
			}
		}
	}
}
