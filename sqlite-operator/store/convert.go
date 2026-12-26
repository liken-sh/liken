package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"
)

// SQLite cannot change the size of the pages of a file with a write-ahead log. So Open
// makes a second file, as it makes the one of a new copy, and moves every row there. Then
// it renames the second file over the first one. A power cut leaves one of the two, and
// each has every commit.
//
// VACUUM would put the tables on other pages than a new copy has them, and
// newSchemaPages counts on those.

// convertedName is the directory of the second file, in that of the copy. A process that
// was killed leaves it there, and nothing in it counts.
const convertedName = "new-pages"

// ErrOldPages means that the file keeps pages of another size than Options ask for. The
// copy works, and a later Open tries again.
var ErrOldPages = errors.New("the file keeps the size of its pages")

// PageSize is how many bytes a page of the file has.
func (s *Store) PageSize() int { return int(s.page) }

// Converted reports whether Open replaced the file by one with other pages and the same
// contents. That one has another inode.
func (s *Store) Converted() bool { return s.converted }

// OldPages wraps ErrOldPages with the reason when the file has pages of another size than
// Options asked for.
func (s *Store) OldPages() error { return s.oldPages }

// convert returns the Store to use from now on. The error is one of that Store.
func (s *Store) convert(ctx context.Context, o Options) (*Store, error) {
	old := func(err error) error {
		return fmt.Errorf("%w, %d bytes, and not %d: %w", ErrOldPages, s.page, o.PageSize, err)
	}
	if !o.Alone {
		s.oldPages = old(errors.New("a program can have the file open"))
		return s, nil
	}
	second := filepath.Join(o.Dir, convertedName)
	if err := s.copyInto(ctx, second, o); err != nil {
		s.oldPages = old(errors.Join(err, os.RemoveAll(second)))
		return s, nil
	}
	if err := s.Close(); err != nil {
		return nil, errors.Join(err, os.RemoveAll(second))
	}
	replaced := putInPlace(o.Dir, second)
	next, err := open(ctx, o, &dirFiles{dir: o.Dir})
	if err != nil {
		return nil, err
	}
	// The first Open is the one that saw how the file was.
	next.fresh, next.found, next.converted = next.fresh || s.fresh, s.found, replaced == nil
	if replaced != nil {
		next.oldPages = old(replaced)
	}
	return next, nil
}

func (s *Store) copyInto(ctx context.Context, second string, o Options) (err error) {
	// The log has pages of the old size, so it must have none when the file changes.
	if err := s.emptyForGood(); err != nil {
		return err
	}
	to, err := open(ctx, Options{Dir: second, Schema: s.schema, PageSize: o.PageSize, BootID: o.BootID}, &dirFiles{dir: second})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, to.Close()) }()
	if err := to.takeAll(s.files.name()); err != nil {
		return fmt.Errorf("copying the rows: %w", err)
	}
	return errors.Join(to.emptyForGood(), to.Sync())
}

// emptyForGood is for a file that nobody else has open.
func (s *Store) emptyForGood() error {
	s.writing.Lock()
	defer s.writing.Unlock()
	return s.writer.guard(func() error {
		if _, _, err := s.writer.c.WALCheckpoint("main", sqlite3.CHECKPOINT_TRUNCATE); err != nil {
			return fmt.Errorf("moving the log into the database: %w", err)
		}
		return nil
	})
}

// takeAll replaces every row of the store, those of the agent too, by the rows of another
// file with the same tables.
func (s *Store) takeAll(from string) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	return s.writer.guard(func() error {
		if err := do(s.writer.c, `ATTACH ? AS old`, from); err != nil {
			return err
		}
		inode, err := s.files.inode()
		if err != nil {
			return err
		}
		if err := s.inUpdate(func(*tx) error {
			tables, err := sameTables(s.writer.c)
			if err != nil {
				return err
			}
			for _, name := range tables {
				if err := takeTable(s.writer.c, name); err != nil {
					return fmt.Errorf("table %q: %w", name, err)
				}
			}
			return do(s.writer.c, `UPDATE main.liken_copy SET inode = ?`, inode)
		}); err != nil {
			return err
		}
		return errors.Join(quickCheck(s.writer), script(s.writer.c, `DETACH old`))
	})
}

// sameTables refuses a file with a table, an index, a trigger, or a view that the schema
// does not have, because it would be gone afterwards.
func sameTables(c *sqlite3.Conn) (tables []string, err error) {
	return tables, each(c, func(row *sqlite3.Stmt) error {
		kind, name := row.ColumnText(0), row.ColumnText(1)
		if !row.ColumnBool(2) {
			return fmt.Errorf("the file has the %s %q, which is not in its schema", kind, name)
		}
		if kind == "table" {
			tables = append(tables, name)
		}
		return nil
	}, `SELECT type, name, EXISTS (SELECT 1 FROM main.sqlite_schema AS new WHERE new.type = o.type AND new.name = o.name)
		FROM old.sqlite_schema AS o WHERE name NOT LIKE 'sqlite\_%' ESCAPE '\'`)
}

func takeTable(c *sqlite3.Conn, name string) error {
	var columns []string
	withoutRowID := false
	if err := errors.Join(
		each(c, func(row *sqlite3.Stmt) error {
			columns = append(columns, row.ColumnText(0))
			return nil
		}, `SELECT name FROM pragma_table_info(?, 'old')`, name),
		each(c, func(row *sqlite3.Stmt) error { withoutRowID = row.ColumnBool(0); return nil },
			`SELECT wr FROM pragma_table_list WHERE schema = 'old' AND name = ?`, name)); err != nil {
		return err
	}
	var list []string
	if !withoutRowID {
		// A column can have one of the names.
		for _, id := range []string{"rowid", "oid", "_rowid_"} {
			if !slices.ContainsFunc(columns, func(c string) bool { return strings.EqualFold(c, id) }) {
				list = append(list, id)
				break
			}
		}
	}
	for _, column := range columns {
		list = append(list, quote(column))
	}
	of := strings.Join(list, ", ")
	// The new file is still small, so the bound of script would end this.
	if err := c.Exec(`DELETE FROM main.` + quote(name) + `; INSERT INTO main.` + quote(name) + ` (` + of + `) SELECT ` + of + ` FROM old.` + quote(name)); err != nil {
		return err
	}
	return each(c, func(row *sqlite3.Stmt) error {
		if want, got := row.ColumnInt64(0), row.ColumnInt64(1); got != want {
			return fmt.Errorf("the new file has %d rows, and the old one %d", got, want)
		}
		return nil
	}, `SELECT (SELECT count(*) FROM old.`+quote(name)+`), (SELECT count(*) FROM main.`+quote(name)+`)`)
}

// putInPlace renames the second file over the first one when no connection has the first
// one, and nobody committed since its log was empty.
func putInPlace(dir, second string) (err error) {
	defer func() { err = errors.Join(err, os.RemoveAll(second)) }()
	memory, err := openRegular(filepath.Join(dir, FileName+"-shm"), os.O_RDWR)
	if err != nil {
		return err
	}
	defer memory.Close()
	// See framesKnown. Until the close, no other connection can open the file.
	alone := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart, Start: everybody, Len: 1}
	if err := unix.FcntlFlock(memory.Fd(), unix.F_OFD_SETLK, &alone); err != nil {
		return fmt.Errorf("another connection has the file open: %w", err)
	}
	for _, of := range []string{dir, second} {
		log, err := openRegular(filepath.Join(of, FileName+"-wal"), os.O_RDONLY)
		if err != nil {
			return err
		}
		info, err := log.Stat()
		if err == nil && info.Size() != 0 {
			err = errors.New("a program wrote to the file meanwhile")
		}
		// The new file must never be beside pages of the old size, also after a power cut.
		if err := errors.Join(err, log.Sync(), log.Close()); err != nil {
			return err
		}
	}
	if err := os.Rename(filepath.Join(second, FileName), filepath.Join(dir, FileName)); err != nil {
		return err
	}
	return syncDirectory(dir)
}
