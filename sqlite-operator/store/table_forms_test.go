package store

import (
	"errors"
	"fmt"
	"testing"
)

// A frame of the log is damaged, and no number says how many edits were synced. Each edit is in
// its table or in liken_lost, or the log stays. Two tables have the same columns, so a page
// that no tree leads to does not say of which one it is.
func TestNoEditIsGoneInSilence(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for form, options := range map[string]string{"with row IDs": "", "without row IDs": " WITHOUT ROWID"} {
		for _, sealed := range []bool{false, true} {
			for _, words := range []int64{1, 3} {
				t.Run(fmt.Sprintf("%s, sealed %t, %d words", form, sealed, words), func(t *testing.T) {
					dir := t.TempDir()
					schema := fmt.Sprintf(`CREATE TABLE t (k TEXT NOT NULL PRIMARY KEY, a TEXT)%s; CREATE TABLE u (k TEXT NOT NULL PRIMARY KEY, a TEXT)%[1]s`, options)
					s := restartedWith(t, dir, testBoot, schema)
					p := program(t, dir)
					for _, table := range []string{"t", "u"} {
						must(t, p, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 120) INSERT INTO `+table+` SELECT i * 10, '0' || hex(randomblob(150)) FROM n`)
					}
					sealAll(t, s)
					must(t, p, `PRAGMA wal_checkpoint(TRUNCATE)`)
					edits := map[string]string{} // the table of each value
					for i := range 14 {
						table, key, value := []string{"t", "u"}[i%2], 10*(1+i*17%120), fmt.Sprintf("edit %02d%0300d", i, 0)
						if i%3 == 0 {
							key = 3 + i*81
						}
						must(t, p, fmt.Sprintf(`INSERT INTO %s VALUES ('%d', '%s') ON CONFLICT(k) DO UPDATE SET a = excluded.a`, table, key, value))
						if edits[value] = table; sealed {
							sealAll(t, s)
						}
					}
					files := contents(t, dir)
					delete(files, FileName+"-shm")
					if err := errors.Join(p.Close(), s.Close()); err != nil {
						t.Fatal(err)
					}
					log := files[FileName+"-wal"]
					ends := endsAt(log)
					// Nobody misses the last commit when no number says that it was synced.
					for frame := words; frame <= ends[len(ends)-2]; frame += int64(*laterEvery) {
						broken := []byte(log)
						for word := range words {
							broken[frameAt(frame)+100+word*testPage/5] ^= 0x15
						}
						files[FileName+"-wal"] = string(broken)
						silent(t, writeFiles(t, files), schema, edits, frame)
					}
				})
			}
		}
	}
}

func silent(t *testing.T, dir, schema string, edits map[string]string, frame int64) {
	t.Helper()
	s := restartedWith(t, dir, testBoot, schema)
	p := program(t, dir)
	gone := 0
	for value, table := range edits {
		if count(t, p, fmt.Sprintf(`SELECT (SELECT count(*) FROM %s WHERE a = '%s') + (SELECT count(*) FROM liken_lost WHERE contents LIKE '%%%[2]s%%')`, table, value)) == 0 {
			gone++
		}
	}
	got := s.Regained()
	if err := errors.Join(p.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	if gone > 0 && (got == nil || len(got.Kept) != 1 || got.PowerCut) {
		t.Errorf("frame %d: %d edits are nowhere, and Open says %+v", frame, gone, got)
	}
}
