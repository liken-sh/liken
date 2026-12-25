package store

import (
	"errors"
	"testing"

	"github.com/ncruces/go-sqlite3"
)

// SQLite puts the error of the disk into the text of a check, where it looks
// like damage. The code in the text is the only difference.
func TestWhatAFindingProves(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for _, c := range []struct {
		name, text string
		want       error
	}{
		{"nothing", "ok", nil},
		{"an index without a row", "row 1 missing from index byx", ErrDamaged},
		{"a broken page", "*** in database main ***\nTree 4 page 4: btreeInitPage() returns error code 11", ErrDamaged},
		{"a page that is not in the file", "*** in database main ***\nTree 4 page 90: unable to get the page. error code=11", ErrDamaged},
		{"a page that the disk does not give", "*** in database main ***\nTree 4 page 4: unable to get the page. error code=266", sqlite3.IOERR},
		{"an overflow page that the disk does not give", "*** in database main ***\nTree 4 page 4 cell 1: failed to get page 9", sqlite3.IOERR},
		{"a page with no memory for it", "*** in database main ***\nTree 4 page 4: unable to get the page. error code=7", ErrMemory},
		{"damage before a page that the disk does not give",
			"*** in database main ***\nTree 4 page 4: btreeInitPage() returns error code 11\nTree 4 page 9: unable to get the page. error code=266", ErrDamaged},
		{"rows missing after a page that the disk does not give",
			"*** in database main ***\nTree 4 page 9: unable to get the page. error code=266\nrow 1 missing from index byx", sqlite3.IOERR},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Finding(c.text)
			if !errors.Is(got, c.want) || c.want != ErrDamaged && errors.Is(got, ErrDamaged) {
				t.Errorf("got the error %v, want %v", got, c.want)
			}
		})
	}
}
