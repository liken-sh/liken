package store

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"testing"
)

// The file is from a drill on virtual machines, with a counter and invented keys as the
// contents. The power failed while the programs wrote and the node was alone. Then one bit
// changed in the 67th frame of the log, and 60 bytes of the root page of the table.
//
// The last edits have no checksum yet. Those before the damaged frame of the log come back as
// doubtful. Nothing in the file proves that somebody saw the others, so they only count, and
// a person keeps the file.
func TestSalvageOfAFileFromADrill(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	files := map[string]string{}
	for _, suffix := range []string{"", "-wal"} {
		f, err := os.Open("testdata/damaged-root-and-log.sqlite" + suffix + ".gz")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		r, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		files[FileName+suffix] = string(data)
	}
	into := t.TempDir()
	found, err := Salvage(t.Context(), writeFiles(t, files), openStore(t, into, `CREATE TABLE edits (id TEXT NOT NULL PRIMARY KEY, value TEXT NOT NULL)`))
	if err != nil || found.Rows != 3017 || found.Doubtful != 3 || found.LeftOut != 8 {
		t.Errorf("got the error %v and %+v, want 3017 rows, 3 doubtful ones, and 8 left out", err, found)
	}
	p := program(t, into)
	for n, doubtful := range map[int]bool{3064: false, 3066: false, 3067: true, 3072: true} {
		if count(t, p, fmt.Sprintf(`SELECT count(*) FROM edits JOIN liken_sync_edits AS s USING (id) WHERE liken_n = %d AND (liken_at < 0) = %t`, n, doubtful)) != 1 {
			t.Errorf("edit %d is not back, or doubtful is not %t", n, doubtful)
		}
	}
}
