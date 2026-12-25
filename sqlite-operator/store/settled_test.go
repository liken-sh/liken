package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The caller saves what Open says, and can end before that. So each Open says it again until
// the caller calls Settled, also when a program went on meanwhile.
func TestOpenSaysItAgainUntilItIsSettled(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, c := range map[string]struct {
		sealed   bool
		recorded int64
		kept     int
	}{
		"everything is back":             {sealed: true},
		"everything is back in doubt":    {recorded: 12},
		"nothing is back, the log stays": {kept: 1},
	} {
		t.Run(name, func(t *testing.T) {
			l := laterCopy(t, c.sealed, insertEdit)
			for try := range 3 {
				s, err := Open(t.Context(), Options{Dir: l.dir, Schema: readSchema(t, small), BootID: "boot-2", Recorded: c.recorded})
				if err != nil {
					t.Fatal(err)
				}
				got := s.Regained()
				if got == nil || got.PowerCut || len(got.Kept) != c.kept || s.FoundCounter() != 1 {
					t.Errorf("try %d: Open says %+v, and found the counter %d", try, got, s.FoundCounter())
				}
				p := program(t, l.dir)
				must(t, p, fmt.Sprintf(`INSERT INTO t VALUES ('more %d', 'x'); UPDATE t SET a = a || '.' WHERE k = 'edit 3'`, try))
				if try == 2 {
					err = s.Settled()
				}
				if err := errors.Join(err, p.Close(), s.Close()); err != nil {
					t.Fatal(err)
				}
			}
			if logs, err := laterLogs(l.dir); err != nil || len(logs) != c.kept {
				t.Errorf("the logs %q are there after Settled, %v", logs, err)
			}
			if c.kept == 0 {
				s := restarted(t, l.dir, "boot-2")
				if s.Regained() != nil || s.FoundCounter() < 12 {
					t.Errorf("after Settled, Open says %+v, and found the counter %d", s.Regained(), s.FoundCounter())
				}
			}
		})
	}
}

// Open ends at each step, and the next one says what is back. Only the caller ends that.
func TestAnOpenThatEndsEarlyIsNotForgotten(t *testing.T) {
	oneGoroutine(t)
	for fails := 1; ; fails += *laterEvery {
		l := laterCopy(t, true, insertEdit)
		n := 0
		end := FailIO(func(op, path string, _ int64) bool {
			if op == "read" || filepath.Dir(path) != l.dir && path != l.dir {
				return false
			}
			n++
			return n >= fails
		})
		s, err := Open(t.Context(), Options{Dir: l.dir, Schema: readSchema(t, small), BootID: "boot-2"})
		end()
		if err == nil {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		}
		again := restarted(t, l.dir, "boot-2")
		if got := again.Regained(); got == nil || got.PowerCut {
			t.Errorf("Open ended at step %d with %v, and the next one says %+v", fails, err, got)
		}
		if n := count(t, program(t, l.dir), `SELECT count(*) FROM t WHERE k LIKE 'edit%'`); n != 10 {
			t.Errorf("Open ended at step %d, and %d of 10 edits are back", fails, n)
		}
		if n < fails {
			return
		}
	}
}

// Nothing is to report after most power cuts, so nothing waits for the caller.
func TestAQuietLogNeedsNoSettled(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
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
	log[frameAt(ends[len(ends)-2]+1)+100] ^= 1
	files[FileName+"-wal"] = string(log)
	dir = writeFiles(t, files)
	s = restarted(t, dir, "boot-2")
	if s.Regained() != nil {
		t.Errorf("Open says %+v", s.Regained())
	}
	wantNoLaterLog(t, dir)
	if err := s.Settled(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); err != nil {
		t.Error(err)
	}
}
