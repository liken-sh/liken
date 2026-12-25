package store

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// Check reads the whole file and returns ErrDamaged, with what SQLite
// found, when its structure is broken. The checksums of the rows find a
// value that changed in a page that is still well formed.
func (s *Store) Check() error {
	return s.prove(func() error {
		s.reading.Lock()
		defer s.reading.Unlock()
		return s.reader.guard(func() error { return quickCheck(s.reader) })
	}())
}

// quickCheck reads the whole file. A program can have a table of its own with a
// collation that only it knows, and SQLite then ends the check of the file with
// a plain error. That is no damage, and the copy must still open, so the check
// goes through the tables and leaves out those that SQLite cannot read.
func quickCheck(c *conn) error {
	err := findDamage(c, `PRAGMA quick_check(10)`)
	if !errors.Is(err, sqlite3.ERROR) {
		return err
	}
	var tables []string
	if err := each(c.c, func(row *sqlite3.Stmt) error {
		tables = append(tables, row.ColumnText(0))
		return nil
	}, `SELECT name FROM sqlite_schema WHERE type = 'table'`); err != nil {
		return fmt.Errorf("listing the tables to check: %w", damage(err))
	}
	for _, table := range tables {
		if err := findDamage(c, `PRAGMA quick_check(`+quote(table)+`)`); err != nil && !errors.Is(err, sqlite3.ERROR) {
			return err
		}
	}
	return nil
}

// findDamage ends at the first finding. SQLite checks the pages of every tree
// first, and notices a page that a tree reaches twice. After that, it reads the
// rows, and in such a tree it might never end.
func findDamage(c *conn, check string) error {
	err := each(c.c, func(row *sqlite3.Stmt) error { return Finding(row.ColumnText(0)) }, check)
	if err != nil && !errors.Is(err, ErrDamaged) {
		return fmt.Errorf("checking the database file: %w", damage(err))
	}
	return err
}

// Finding is what one row of quick_check or integrity_check proves: nothing when
// it is "ok", and otherwise ErrDamaged. When the disk or the memory failed during
// the check, SQLite says that in the same text, but the file can be whole. The
// result is then an sqlite3.IOERR or an ErrMemory, and the check proves nothing.
func Finding(text string) error {
	if text == "ok" {
		return nil
	}
	switch code := unreadable(text); code {
	case 0:
		return fmt.Errorf("%w: %s", ErrDamaged, text)
	case sqlite3.NOMEM:
		return fmt.Errorf("the check of the file proves nothing: %w: %s", ErrMemory, text)
	default:
		return fmt.Errorf("the disk failed, so the check of the file proves nothing: %w: %s", code, text)
	}
}

var pageError = regexp.MustCompile(`unable to get the page\. error code=(\d+)|failed to get page`)

// unreadable is the error of a page that SQLite could not get, and 0 for a
// finding about the contents of the file. The check goes on after such a page,
// and each later finding can come from it, so only the first one counts.
func unreadable(findings string) sqlite3.ErrorCode {
	for line := range strings.Lines(findings) {
		if strings.HasPrefix(line, "***") {
			continue // the name of the database
		}
		found := pageError.FindStringSubmatch(line)
		if found == nil {
			return 0
		}
		extended, err := strconv.ParseUint(found[1], 10, 16)
		if err != nil {
			return sqlite3.IOERR // SQLite does not say which error it was.
		}
		// The text has the extended code, such as 266 for a read that failed.
		var code sqlite3.ErrorCode
		if errors.As(sqlite3.ExtendedErrorCode(extended), &code) && code != sqlite3.CORRUPT {
			return code
		}
		return 0
	}
	return 0
}
