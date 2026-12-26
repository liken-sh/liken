package store

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// likeLeftovers damages three words in the first frame of the second commit. The later
// commits then look like those that a killed process left behind.
func likeLeftovers(t *testing.T, files map[string]string) {
	t.Helper()
	log := []byte(files[FileName+"-wal"])
	at := frameAt(endsAt(string(log))[0]+1) + frameHeader
	for _, word := range []int64{0, testPage / 10, testPage / 2} {
		log[at+word] ^= 0x5a
		log[at+word+1] ^= 0x33
	}
	files[FileName+"-wal"] = string(log)
}

// Damage can make a synced commit look like what a killed process left. The number that the
// agent recorded, or that another node confirmed, shows that it is none. Then it comes back,
// and Open says that this was damage. The same holds for edits with a checksum, and for more
// than one commit, but there the log stays with the others. Without all that, Open cannot
// tell. It says how many edits there were, and keeps nothing.
func TestDamageThatLooksLikeAKilledCommit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, c := range map[string]struct {
		recorded, held     int64
		sealed, one        bool
		back, notShown     int64
		powerCut, logStays bool
	}{
		"nothing speaks against it": {one: true, notShown: 10, powerCut: true},
		"the older ones are here":   {recorded: 1, held: 1, one: true, notShown: 10, powerCut: true},
		"the agent recorded them":   {recorded: 12, one: true, back: 10},
		"another node has them":     {held: 12, one: true, back: 10},
		"they have a checksum":      {sealed: true, one: true, back: 10},
		"many commits":              {logStays: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := opened(t, dir)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('old', 'x')`)
			sealAll(t, s)
			must(t, p, fmt.Sprintf(`PRAGMA wal_checkpoint(TRUNCATE); BEGIN; UPDATE liken_state SET held_through = %d; INSERT INTO t VALUES ('first', 'x'); COMMIT`, c.held))
			if c.one {
				must(t, p, `BEGIN`)
			}
			for i := range 10 {
				must(t, p, fmt.Sprintf(insertEdit, i))
			}
			if c.one {
				must(t, p, `COMMIT`)
			}
			if c.sealed {
				sealAll(t, s)
			}
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			if err := errors.Join(p.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			likeLeftovers(t, files)
			dir = writeFiles(t, files)
			s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: "boot-2", Recorded: c.recorded})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			got, n := s.Regained(), count(t, program(t, dir), `SELECT count(*) FROM t WHERE k LIKE 'edit%'`)
			if got == nil {
				t.Fatal("Open says nothing")
			}
			if n != c.back || int64(got.NotShown) != c.notShown || got.PowerCut != c.powerCut || got.Kept != nil != c.logStays {
				t.Errorf("%d edits are back, and Open says %+v, want %+v", n, got, c)
			}
		})
	}
}

// What another node has comes back from there, when Open took the edits for leftovers.
func TestAPeerGivesBackWhatLooksLikeLeftovers(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	p := newPair(t, "a", "b")
	defer p.close()
	p.exec("a", `INSERT INTO t VALUES ('old', 'x')`)
	p.round()
	must(t, p.n["a"].program, `PRAGMA wal_checkpoint(TRUNCATE)`)
	for i := range 10 {
		p.exec("a", fmt.Sprintf(insertEdit, i))
	}
	p.deliver()
	want := p.rows("b")
	if strings.Count(want, "edit") != 10 {
		t.Fatalf("the other node has %q", want)
	}
	files := contents(t, p.n["a"].dir)
	delete(files, FileName+"-shm")
	p.stop("a")
	likeLeftovers(t, files)
	p.n["a"].dir = writeFiles(t, files)
	p.must(p.again("a", "boot-2"))
	t.Logf("Open says %+v", p.n["a"].store.Regained())
	p.round()
	if got := p.rows("a"); got != want {
		t.Errorf("the copy has %q, and the other node %q", got, want)
	}
}

// A power cut also leaves the header of a frame and loses its contents. The number in the
// frame still proves its neighbor, and Open does not take that for a killed commit.
func TestALostBlockIsNoLeftover(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, fill := range map[string]func(block, salts []byte){
		"zeros":                       func(block, _ []byte) { clear(block) },
		"an earlier round of the log": func(block, salts []byte) { older(block, salts) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := opened(t, dir)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('old', 'x')`)
			sealAll(t, s)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('first', 'x')`)
			for i := range 10 {
				must(t, p, fmt.Sprintf(insertEdit, i))
			}
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			if err := errors.Join(p.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			log := []byte(files[FileName+"-wal"])
			next := frameAt(endsAt(string(log))[0] + 1)
			block := (next + frameHeader + blockSize - 1) / blockSize * blockSize // the first after its header
			fill(log[block:][:blockSize], log[16:24])
			// The header of the next frame is in the lost block. So the one after it is the
			// first that proves its neighbor.
			files[FileName+"-wal"] = string(log)
			dir = writeFiles(t, files)
			s = restarted(t, dir, "boot-2")
			got := s.Regained()
			if got == nil || !got.PowerCut || got.NotShown != 0 || got.LeftOut < 9 || got.Doubtful+got.Rows != 0 {
				t.Errorf("Open says %+v", got)
			}
		})
	}
}

// older gives each frame header in a block the salts of the round before.
func older(block, salts []byte) {
	for at := 0; at+8 <= len(block); at++ {
		if string(block[at:at+8]) == string(salts) {
			binary.BigEndian.PutUint32(block[at:], binary.BigEndian.Uint32(salts)-1)
			block[at+4] ^= 0xff
		}
	}
}

// The agent can stop between Open and the move of a log to another place. The rows that
// came back have raised the counter of the file then. The next Open says the same as the
// first one nevertheless, and the log stays.
func TestTheNextOpenSaysTheSameOfALog(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	kept := 0
	for block := int64(1); block < 16; block += 2 {
		for _, recorded := range []int64{2, 6, 10, 14} {
			l := laterCopy(t, false, insertEdit, `DELETE FROM t WHERE k = 'edit 3'`, `DELETE FROM t WHERE k = 'edit 4'`, `INSERT INTO t VALUES ('last', 'x')`)
			log := []byte(l.files[FileName+"-wal"])
			clear(log[frameAt(hurt)/blockSize*blockSize:][:2*blockSize])
			clear(log[(int64(len(log))/blockSize-block)*blockSize:][:blockSize])
			l.files[FileName+"-wal"] = string(log)
			dir := writeFiles(t, l.files)
			var first *Regained
			for try, boot := range []string{"boot-2", "boot-2", "boot-3"} {
				o := Options{Dir: dir, Schema: readSchema(t, small), BootID: boot}
				if try < 2 {
					o.Recorded = recorded // It is gone after a restart of the machine.
				}
				s, err := Open(t.Context(), o)
				if err != nil {
					t.Fatal(err)
				}
				got := s.Regained()
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				if try == 0 {
					if first = got; first == nil || first.Kept == nil {
						break
					}
					kept++
				} else if got == nil || got.PowerCut != first.PowerCut || !slices.Equal(got.Kept, first.Kept) {
					t.Errorf("block %d, recorded %d: Open says %+v first, and %+v in try %d", block, recorded, first, got, try+1)
				}
			}
		}
	}
	if kept == 0 {
		t.Error("no log was kept")
	}
}

// The part of the log after a power cut can have several contents of a row. LeftOut counts
// each row once, so it is never more than the edits that are gone.
func TestSeveralContentsAfterAPowerCut(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := opened(t, dir)
	p := program(t, dir)
	must(t, p, `INSERT INTO t VALUES ('old', 'x')`)
	sealAll(t, s)
	must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('first', 'x')`)
	for i, size := range []int{118, 236, 118} { // The deleted rows stay on pages that are free.
		must(t, p, fmt.Sprintf(`DELETE FROM t WHERE k LIKE 'edit %%'; WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 27)
			INSERT INTO t SELECT 'edit ' || i, '%d ' || hex(zeroblob(%d)) FROM n`, i, size))
	}
	files := contents(t, dir)
	delete(files, FileName+"-shm")
	if err := errors.Join(p.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	log := []byte(files[FileName+"-wal"])
	clear(log[frameAt(hurt)/blockSize*blockSize:][:blockSize])
	files[FileName+"-wal"] = string(log)
	s = restarted(t, writeFiles(t, files), "boot-2")
	if got := s.Regained(); got == nil || !got.PowerCut || got.Rows+got.Doubtful+got.Lost != 0 || got.LeftOut == 0 || got.LeftOut > 28 {
		t.Errorf("Open says %+v", got)
	}
}

// An Open that ended before it knew the numbers leaves a copy of the log without them.
// Programs can have raised the counter since then. So the log stays for a person, also when
// the counter is high enough now.
func TestALogWithoutNumbersCountsAsDamaged(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	l := laterCopy(t, false, insertEdit, `DELETE FROM t WHERE k = 'edit 3'`, `INSERT INTO t VALUES ('last', 'x')`)
	log := []byte(l.files[FileName+"-wal"])
	clear(log[frameAt(hurt)/blockSize*blockSize:][:2*blockSize])
	l.files[FileName+"-wal"] = string(log)
	kept := func(files map[string]string) *Regained {
		t.Helper()
		s := restarted(t, writeFiles(t, files), "boot-2")
		if s.Regained() == nil || s.Regained().LeftOut == 0 {
			t.Fatalf("Open says %+v, so this tests nothing", s.Regained())
		}
		return s.Regained()
	}
	if got := kept(l.files); !got.PowerCut || got.Kept != nil {
		t.Errorf("Open says %+v of a power cut", got)
	}
	l.files[laterName+fmt.Sprintf("%020d", 1)] = l.files[FileName+"-wal"]
	delete(l.files, FileName+"-wal")
	if got := kept(l.files); got.PowerCut || len(got.Kept) != 1 {
		t.Errorf("Open says %+v of a log that an earlier Open left", got)
	}
}

// Nobody has a file open, the disk damages its log, and a program goes on with it before the
// agent does. Its edits get the numbers of those behind the damage. No number says how many
// edits are gone then, so the log stays, and every Open says the same.
func TestAProgramGoesOnAfterTheDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, recorded := range []int64{12, 40} { // The program raises the counter over 12.
		for _, sealed := range []bool{false, true} {
			dir := t.TempDir()
			s := opened(t, dir)
			p := program(t, dir)
			must(t, p, `INSERT INTO t VALUES ('old', 'x')`)
			sealAll(t, s)
			must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('first', 'x')`)
			for i := range 10 {
				must(t, p, fmt.Sprintf(insertEdit, i))
				if i == 0 && sealed {
					sealAll(t, s)
				}
			}
			files := contents(t, dir)
			delete(files, FileName+"-shm")
			if err := errors.Join(p.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			log := []byte(files[FileName+"-wal"])
			log[frameAt(endsAt(string(log))[0]+1)+100] ^= 1
			files[FileName+"-wal"] = string(log)
			dir = writeFiles(t, files)
			p = program(t, dir)
			must(t, p, `BEGIN; INSERT INTO t VALUES ('often', '0')`)
			for i := range 20 {
				must(t, p, fmt.Sprintf(`UPDATE t SET a = '%d' WHERE k = 'often'`, i))
			}
			must(t, p, `COMMIT`)
			files = contents(t, dir)
			delete(files, FileName+"-shm")
			dir = writeFiles(t, files)
			for try := range 2 {
				s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot, Recorded: recorded})
				if err != nil {
					t.Fatal(err)
				}
				q := program(t, dir)
				got, n := s.Regained(), int(count(t, q, `SELECT count(*) FROM t WHERE k LIKE 'edit%'`))
				if err := errors.Join(q.Close(), s.Close()); err != nil {
					t.Fatal(err)
				}
				if recorded == 40 && n == 10 && got != nil && !got.PowerCut && got.Kept == nil {
					continue
				}
				if got == nil || got.PowerCut || got.NotShown != 0 || len(got.Kept) != 1 || got.LeftOut != 10-n || n > 1 {
					t.Errorf("recorded %d, sealed %t, try %d: %d edits are back, and Open says %+v", recorded, sealed, try, n, got)
				}
			}
		}
	}
}

// One bit of the last commit is wrong. Nobody misses a commit that nobody synced. When a
// number says that it was synced, Open says so, and the log stays with what is not back.
func TestADamagedLastCommit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, recorded := range []int64{0, 12} {
		dir := t.TempDir()
		s := opened(t, dir)
		p := program(t, dir)
		for i := range 12 {
			must(t, p, fmt.Sprintf(insertEdit, i))
		}
		files := contents(t, dir)
		delete(files, FileName+"-shm")
		if err := errors.Join(p.Close(), s.Close()); err != nil {
			t.Fatal(err)
		}
		log := []byte(files[FileName+"-wal"])
		ends := endsAt(string(log))
		for frame := ends[len(ends)-2] + 1; frame < ends[len(ends)-1]; frame++ {
			log[frameAt(frame)+100] ^= 1
			files[FileName+"-wal"] = string(log)
			log[frameAt(frame)+100] ^= 1
			dir = writeFiles(t, files)
			s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot, Recorded: recorded})
			if err != nil {
				t.Fatal(err)
			}
			q := program(t, dir)
			got, n := s.Regained(), int(count(t, q, `SELECT count(*) FROM t`))
			if err := errors.Join(q.Close(), s.Close()); err != nil {
				t.Fatal(err)
			}
			if recorded == 0 && (got != nil || n != 11) {
				t.Errorf("frame %d: %d rows, and Open says %+v", frame, n, got)
			}
			if recorded > 0 && (got == nil || got.PowerCut || n == 11 != (len(got.Kept) == 1)) {
				t.Errorf("frame %d: %d rows, and Open says %+v", frame, n, got)
			}
		}
	}
}

// Without a restart of the machine there was no power cut, whatever the log looks like.
func TestZerosInTheSameBootAreDamage(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, boot := range []string{testBoot, "boot-2"} {
		l := laterCopy(t, false, insertEdit)
		log := []byte(l.files[FileName+"-wal"])
		clear(log[frameAt(hurt)/blockSize*blockSize:][:2*blockSize])
		l.files[FileName+"-wal"] = string(log)
		dir := writeFiles(t, l.files)
		for range 2 {
			s := restarted(t, dir, boot)
			got := s.Regained()
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if boot == testBoot && (got == nil || got.PowerCut || len(got.Kept) != 1) || boot != testBoot && got != nil && !got.PowerCut {
				t.Errorf("%s: Open says %+v", boot, got)
			}
		}
	}
}

// When the disk refuses to cut the log, the next Open uses the copy that is there.
func TestOneCopyOfALogThatCannotBeCut(t *testing.T) {
	oneGoroutine(t)
	l := laterCopy(t, true, insertEdit)
	end := FailIO(func(op, path string, _ int64) bool {
		return op == "write" && path == filepath.Join(l.dir, FileName+"-wal")
	})
	for range 3 {
		if _, err := Open(t.Context(), Options{Dir: l.dir, Schema: readSchema(t, small), BootID: "boot-2"}); err == nil {
			t.Error("Open gave no error")
		}
	}
	end()
	if logs, err := laterLogs(l.dir); err != nil || len(logs) != 1 {
		t.Errorf("there are the copies %q, %v", logs, err)
	}
	s := restarted(t, l.dir, "boot-2")
	if got := s.Regained(); got == nil || got.Rows != 11 {
		t.Errorf("Open says %+v", got)
	}
}

// Two blocks of an import are lost in a power cut. A program relies on all or nothing of a
// transaction, so nothing of it is there, as with SQLite alone, and nothing of the commits
// after it.
func TestNoPartOfATransactionAfterAPowerCut(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, sealed := range []bool{false, true} {
		dir := t.TempDir()
		s := opened(t, dir)
		p := program(t, dir)
		must(t, p, `INSERT INTO t VALUES ('first', 'x')`)
		before := endsAt(contents(t, dir)[FileName+"-wal"])
		must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300) INSERT INTO t SELECT 'import ' || i, hex(zeroblob(100)) FROM n`)
		if sealed {
			sealAll(t, s)
		}
		must(t, p, `INSERT INTO t VALUES ('last', 'x')`)
		files := contents(t, dir)
		delete(files, FileName+"-shm")
		if err := errors.Join(p.Close(), s.Close()); err != nil {
			t.Fatal(err)
		}
		log := []byte(files[FileName+"-wal"])
		// With small pages, the lost blocks have the contents and the versions of some rows.
		lost := 0
		if testPage < blockSize {
			lost = 2 * blockSize / 200
		}
		clear(log[(frameAt(before[len(before)-1]+5)/blockSize+1)*blockSize:][:2*blockSize])
		files[FileName+"-wal"] = string(log)
		dir = writeFiles(t, files)
		s = restarted(t, dir, "boot-2")
		if n := count(t, program(t, dir), `SELECT count(*) FROM t`); n != 1 {
			t.Errorf("sealed %t: %d rows are there, want 1", sealed, n)
		}
		if got := s.Regained(); got == nil || !got.PowerCut || got.Kept != nil || got.LeftOut > 301 || got.LeftOut < 301-lost || got.Lost != 0 {
			t.Errorf("sealed %t: Open says %+v", sealed, got)
		}
	}
}

// The program that goes on edits the row of the lost edits, and its version then has their
// numbers in its run. The last of the lost edits is not gone in silence, also when the next
// Open comes after one more edit.
func TestAProgramGoesOnWithTheSameRow(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, sealed := range []bool{false, true} {
		for _, updates := range []int{1, 5, 20} {
			for _, pause := range []time.Duration{0, 100 * time.Millisecond} {
				for _, recorded := range []int64{0, 12, 40} {
					dir := t.TempDir()
					s := opened(t, dir)
					p := program(t, dir)
					must(t, p, `INSERT INTO t VALUES ('row', 'x')`)
					sealAll(t, s)
					must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('first', 'x')`)
					for i := range 10 {
						must(t, p, fmt.Sprintf(`UPDATE t SET a = 'edit %d' WHERE k = 'row'`, i))
					}
					if sealed {
						sealAll(t, s)
					}
					files := contents(t, dir)
					delete(files, FileName+"-shm")
					if err := errors.Join(p.Close(), s.Close()); err != nil {
						t.Fatal(err)
					}
					log := []byte(files[FileName+"-wal"])
					log[frameAt(endsAt(string(log))[0]+1)+100] ^= 1
					files[FileName+"-wal"] = string(log)
					dir = writeFiles(t, files)
					time.Sleep(pause) // The program's edits are the later ones then.
					p = program(t, dir)
					must(t, p, `BEGIN`)
					for i := range updates {
						must(t, p, fmt.Sprintf(`UPDATE t SET a = 'new %d' WHERE k = 'row'`, i))
					}
					must(t, p, `COMMIT`)
					files = contents(t, dir)
					delete(files, FileName+"-shm")
					dir = writeFiles(t, files)
					for try := range 2 {
						s, err := Open(t.Context(), Options{Dir: dir, Schema: readSchema(t, small), BootID: testBoot, Recorded: recorded})
						if err != nil {
							t.Fatal(err)
						}
						q := program(t, dir)
						n := count(t, q, `SELECT (SELECT count(*) FROM t WHERE a LIKE 'edit 9%') + (SELECT count(*) FROM liken_lost WHERE contents LIKE '%edit 9%')`)
						if both := count(t, q, `SELECT count(*) FROM t JOIN liken_lost ON contents = json_object('a', a)`); both != 0 {
							t.Errorf("sealed %t, %d updates, recorded %d, pause %s, try %d: a row that did not lose has a record", sealed, updates, recorded, pause, try)
						}
						last := count(t, q, fmt.Sprintf(`SELECT (SELECT count(*) FROM t WHERE a LIKE 'new %d%%') + (SELECT count(*) FROM liken_lost WHERE contents LIKE '%%new %[1]d%%')`, updates-1))
						must(t, q, `UPDATE t SET a = a || '.' WHERE k = 'row'`)
						got := s.Regained()
						if err := errors.Join(q.Close(), s.Close()); err != nil {
							t.Fatal(err)
						}
						if last == 0 {
							t.Errorf("sealed %t, %d updates, recorded %d, pause %s, try %d: the edit that the program made last is nowhere, and Open says %+v", sealed, updates, recorded, pause, try, got)
						}
						if n == 0 && (got == nil || got.LeftOut == 0 || len(got.Kept) != 1) {
							t.Errorf("sealed %t, %d updates, recorded %d, pause %s, try %d: the edit is nowhere, and Open says %+v", sealed, updates, recorded, pause, try, got)
						}
					}
				}
			}
		}
	}
}

// The program that goes on covers the commit of some edits, and not the one that gave them a
// checksum. That has the versions of the edits without their contents. The agent had seen the
// edits, and no row is built on them. So this is no leftover of a killed process, and each
// Open says so.
func TestASealAloneIsNoKilledCommit(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, more := range []int{0, 5} { // The counter is then at the number of the edit, or over it.
		dir := t.TempDir()
		s := opened(t, dir)
		p := program(t, dir)
		must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300) INSERT INTO t SELECT i, 'old' FROM n`)
		sealAll(t, s)
		must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('first', 'x')`)
		must(t, p, `UPDATE t SET a = 'edit' WHERE k LIKE '%0'`)
		sealAll(t, s)
		files := contents(t, dir)
		delete(files, FileName+"-shm")
		if err := errors.Join(p.Close(), s.Close()); err != nil {
			t.Fatal(err)
		}
		log := []byte(files[FileName+"-wal"])
		ends := endsAt(string(log))
		log[frameAt(ends[0]+1)+100] ^= 1
		files[FileName+"-wal"] = string(log)
		dir = writeFiles(t, files)
		p = program(t, dir)
		must(t, p, `BEGIN; UPDATE t SET a = 'other' WHERE k LIKE '%5'`)
		for range more {
			must(t, p, `UPDATE t SET a = a || 'x' WHERE k = '5'`)
		}
		must(t, p, `COMMIT`)
		files = contents(t, dir)
		delete(files, FileName+"-shm")
		if now := endsAt(files[FileName+"-wal"]); now[1] < ends[1] || now[1] >= ends[2] {
			t.Fatalf("the commits end at %d, and ended at %d, so this tests nothing", now, ends)
		}
		dir = writeFiles(t, files)
		for try := range 3 {
			s := restarted(t, dir, testBoot)
			got := s.Regained()
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if got == nil || got.PowerCut || got.NotShown != 0 || got.LeftOut != 30 || len(got.Kept) != 1 {
				t.Errorf("%d more updates, try %d: Open says %+v", more, try, got)
			}
		}
	}
}

// The CSI plugin holds a connection while a pod has the copy mounted. No program then reads the
// log again from its start, so damage in it cuts nothing off, and no number is given twice. The
// agent and the plugin are in one pod, though. When both are down and no program has a
// connection open either, the next one ends at the damage.
func TestAConnectionThatStaysOpenKeepsTheLog(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, stays := range []bool{true, false} {
		dir := t.TempDir()
		s := opened(t, dir)
		p := program(t, dir)
		must(t, p, `INSERT INTO t VALUES ('old', 'x')`)
		sealAll(t, s)
		must(t, p, `PRAGMA wal_checkpoint(TRUNCATE); INSERT INTO t VALUES ('first', 'x')`)
		for i := range 10 {
			must(t, p, fmt.Sprintf(insertEdit, i))
		}
		holder, err := openProgram(filepath.Join(dir, FileName))
		if err != nil {
			t.Fatal(err)
		}
		// Otherwise the last connection moves the log into the database when it closes.
		if _, err := holder.Config(sqlite3.DBCONFIG_NO_CKPT_ON_CLOSE, true); err != nil {
			t.Fatal(err)
		}
		must(t, holder, `PRAGMA schema_version`)
		if err := errors.Join(p.Close(), s.Close()); err != nil {
			t.Fatal(err)
		}
		if !stays {
			if err := holder.Close(); err != nil {
				t.Fatal(err)
			}
		}
		breakLog(t, dir, frameAt(endsAt(contents(t, dir)[FileName+"-wal"])[0]+1)+100)
		p = program(t, dir)
		must(t, p, `INSERT INTO t VALUES ('new', 'x')`)
		seq := count(t, p, `SELECT seq FROM liken_state`)
		n := count(t, p, `SELECT count(*) FROM t WHERE k LIKE 'edit%'`)
		if stays && (seq != 13 || n != 10) || !stays && (seq != 3 || n != 0) {
			t.Errorf("a connection stays %t: the counter is %d, and %d of 10 edits are there", stays, seq, n)
		}
		s = restarted(t, dir, testBoot)
		if got := s.Regained(); stays != (got == nil) {
			t.Errorf("a connection stays %t: Open says %+v", stays, got)
		}
		if stays {
			if err := holder.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A program is killed during a commit that has a page with an older edit of this copy. Then the
// row of another node wins over that edit, and liken_lost has it. The page is behind the last
// commit, and nothing is damaged or missing.
func TestAKilledCommitAfterAConflict(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, rows := range []int{100, 300} {
		p := newPair(t, "a", "b")
		p.exec("a", fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < %d) INSERT INTO t SELECT printf('%%05d', i), hex(randomblob(150)) FROM n`, rows))
		p.exec("a", `INSERT INTO t VALUES ('row', 'x')`)
		p.round()
		must(t, p.n["a"].program, `PRAGMA wal_checkpoint(TRUNCATE)`)
		p.exec("a", `UPDATE t SET a = 'mine' WHERE k = 'row'`)
		for range 5 {
			p.now += 2000
			p.take("a")(p.n["a"].copy.Tick(p.now))
		}
		p.sent, p.from = nil, nil // b does not get it.
		p.now += 1000
		p.exec("b", `UPDATE t SET a = 'theirs' WHERE k = 'row'`)

		dir := p.n["a"].dir
		files := contents(t, dir)
		delete(files, FileName+"-shm")
		killed := writeFiles(t, files)
		q := program(t, killed)
		must(t, q, `UPDATE t SET a = a || '.' WHERE k <> 'row'`)
		whole := contents(t, killed)[FileName+"-wal"]

		p.deliver()
		files = contents(t, dir)
		delete(files, FileName+"-shm")
		log := files[FileName+"-wal"]
		if len(log) >= len(whole) {
			t.Fatalf("the log has %d bytes, and %d with the killed commit, so this tests nothing", len(log), len(whole))
		}
		files[FileName+"-wal"] = log + whole[len(log):]
		dir = writeFiles(t, files)
		s := restartedWith(t, dir, "boot", pairSchema)
		if n := count(t, program(t, dir), `SELECT count(*) FROM t JOIN liken_lost WHERE a = 'theirs' AND contents LIKE '%mine%'`); n != 1 {
			t.Fatalf("%d rows: the edit of the other node did not win, so this tests nothing", rows)
		}
		if got := s.Regained(); got == nil || !got.PowerCut || got.Kept != nil || got.LeftOut != rows {
			t.Errorf("%d rows: Open says %+v", rows, got)
		}
	}
}
