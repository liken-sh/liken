package store

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/ext/serdes"
	"github.com/ncruces/go-sqlite3/vfs"
)

// damaged is a file that cannot be trusted, with two connections.
type damaged struct {
	// conn scans the tables. reads looks up a single row meanwhile. When such a
	// read finds a damaged page, SQLite looks up the place of every open scan of
	// that connection again. Next to a damaged row ID it finds an earlier place,
	// and the scan would come back to the same row for ever.
	*conn
	reads  *conn
	vfs    string
	most   int64
	flat   bool
	failed *unread
}

var damagedCount atomic.Int64

func openDamaged(ctx context.Context, files readOnlyVFS) (*damaged, error) {
	if _, err := os.Stat(filepath.Join(files.dir, FileName)); err != nil {
		return nil, err
	}
	d := &damaged{vfs: fmt.Sprint("liken-damaged-", damagedCount.Add(1)), most: entriesIn(files.path(FileName), files.logPath(), files.page, files.failed), flat: files.flat, failed: files.failed}
	vfs.Register(d.vfs, files)
	if err := d.open(ctx); err != nil {
		return nil, errors.Join(err, d.close())
	}
	return d, nil
}

func (d *damaged) open(ctx context.Context) (err error) {
	defer func() {
		if ranOut(recover()) {
			err = ErrMemory
		}
	}()
	if d.conn, err = d.connect(ctx); err != nil {
		return err
	}
	d.reads, err = d.connect(ctx)
	return err
}

func (d *damaged) connect(ctx context.Context) (*conn, error) {
	c, err := sqlite3.OpenFlags("file:/"+FileName+"?vfs="+d.vfs, sqlite3.OPEN_READONLY|sqlite3.OPEN_URI)
	if err != nil {
		return nil, err
	}
	made := &conn{c: c, stmts: map[string]*sqlite3.Stmt{}}
	interruptWith(ctx, c, func() int64 { return d.most })
	_, trust := c.Config(sqlite3.DBCONFIG_TRUSTED_SCHEMA, false)
	// EXCLUSIVE keeps the index of the log in the memory of this process, so
	// the file for it is not used. writable_schema makes SQLite go on after a
	// broken entry of the schema. It gives no way to write here.
	mode := "EXCLUSIVE"
	if d.flat {
		mode = "NORMAL" // Each statement then looks for a change of the file.
	}
	return made, errors.Join(trust, script(c, `PRAGMA locking_mode = `+mode+`;
		PRAGMA writable_schema = ON;
		PRAGMA cell_size_check = ON`))
}

// attempt runs one read of the damaged file, whose first result is the damage
// that it found. A damaged page can make SQLite ask for more memory than there
// is. That read then ends, and the next one has a new connection.
func (d *damaged) attempt(ctx context.Context, read func() (problem, err error)) (problem, err error) {
	defer func() {
		if ranOut(recover()) {
			// Nobody uses them again, and they have only read. The next connection
			// goes on with the work that the scan has left.
			left := begin(d.c)
			errors.Join(d.conn.end(), d.reads.end())
			d.conn, d.reads = nil, nil
			d.failed.note(ErrMemory)
			problem, err = ErrMemory, d.open(ctx)
			if err == nil {
				end(d.c, left, nil)
			}
		}
	}()
	return read()
}

func (d *damaged) close() error {
	defer vfs.Unregister(d.vfs)
	return errors.Join(d.conn.close(), d.reads.close())
}

// entriesIn adds the numbers of entries that the pages of the files say they
// have. That is how much a scan of the whole file can find. The space for a few
// restarts of a scan at each page comes on top. A page that the disk does not give
// here can come later, so it counts as a full one.
func entriesIn(database, log string, page pageSize, failed *unread) (all int64) {
	const restarts = 200
	mostEntries := int64(page.mostCells())
	for name, first := range map[string]int64{database: 0, log: walHeader} {
		f, err := openRegular(name, os.O_RDONLY)
		if err != nil {
			continue // An absent log has no entries, and openDamaged looked for the file.
		}
		stride := int64(page)
		if first > 0 {
			stride += frameHeader
		}
		header := make([]byte, 5)
		for at := first; ; at += stride {
			_, err := keptFile{f}.ReadAt(header, at)
			if diskFailed(err) {
				failed.disk(err)
				all += restarts + mostEntries
				continue
			}
			if err != nil {
				break
			}
			all += restarts + min(int64(binary.BigEndian.Uint16(header[3:])), mostEntries)
		}
		f.Close()
	}
	return all + mostEntries // The first page has another header.
}

// The log has a header, and each page in it has one of its own.
const (
	walHeader   = 32 + frameHeader
	frameHeader = 24
)

// readOnlyVFS has the database and the log of one directory. It opens both
// for reads only and takes no lock, so nobody else may write to them.
type readOnlyVFS struct {
	dir     string
	page    pageSize
	withLog bool
	// pages, by their number from 1, replace those of the database.
	pages map[int64][]byte
	// flat is whether the pages of the log are read as pages of the database, from
	// the places in moved. SQLite then sees no log.
	flat   bool
	moved  map[int64]int64
	failed *unread
	// log is the path of the log when it is another one than that of the database.
	log string
}

func (v readOnlyVFS) logPath() string { return cmp.Or(v.log, v.path(FileName+"-wal")) }

func (v readOnlyVFS) path(name string) string { return filepath.Join(v.dir, filepath.Base(name)) }

func (v readOnlyVFS) Open(name string, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	if name == "" {
		return &temporaryFile{dir: v.dir}, flags, nil
	}
	flags = flags&^(vfs.OPEN_READWRITE|vfs.OPEN_CREATE) | vfs.OPEN_READONLY
	isLog := strings.HasSuffix(name, "-wal")
	if isLog && !v.withLog {
		return &readOnlyFile{}, flags, nil
	}
	f, err := openRegular(v.path(name), os.O_RDONLY)
	if isLog && errors.Is(err, os.ErrNotExist) {
		return &readOnlyFile{}, flags, nil // It is as good as an empty log.
	}
	if err != nil {
		return nil, flags, sqlite3.CANTOPEN
	}
	info, err := f.Stat()
	if err != nil {
		return nil, flags, errors.Join(sqlite3.CANTOPEN, f.Close())
	}
	file := &readOnlyFile{file: &keptFile{f}, page: int64(v.page), size: info.Size(), failed: v.failed}
	if flags&vfs.OPEN_MAIN_DB != 0 {
		file.database, file.pages = true, v.pages
		file.size = max(file.size, sizeInHeader(file.file, v.page, v.failed))
		if v.flat && len(v.moved) > 0 {
			log, err := openRegular(v.logPath(), os.O_RDONLY)
			if err != nil {
				return nil, flags, errors.Join(sqlite3.CANTOPEN, f.Close())
			}
			file.log, file.moved = &keptFile{log}, v.moved
			for page := range v.moved {
				file.size = max(file.size, page*int64(v.page))
			}
		}
	}
	return file, flags, nil
}

// sizeInHeader is the size that the first page gives. SQLite refuses a file
// that is shorter, so the reader says that the rest is there, and gives an
// error for each page of it.
func sizeInHeader(f *keptFile, page pageSize, failed *unread) int64 {
	header := make([]byte, 100)
	_, err := f.ReadAt(header, 0)
	if diskFailed(err) {
		failed.disk(err)
	}
	if err != nil || string(header[:15]) != "SQLite format 3" {
		return 0
	}
	return int64(binary.BigEndian.Uint32(header[28:])) * int64(page)
}

func (v readOnlyVFS) Delete(string, bool) error { return sqlite3.READONLY }

func (v readOnlyVFS) Access(name string, _ vfs.AccessFlag) (bool, error) {
	if v.flat && filepath.Base(name) != FileName {
		return false, nil
	}
	_, err := os.Stat(v.path(name))
	return err == nil, nil
}

func (v readOnlyVFS) FullPathname(name string) (string, error) { return name, nil }

type readOnlyFile struct {
	database bool // and not the log
	file     *keptFile
	page     int64 // the size of one
	size     int64
	pages    map[int64][]byte
	log      *keptFile
	moved    map[int64]int64 // to a place in the log
	failed   *unread
}

func (f *readOnlyFile) ReadAt(p []byte, at int64) (n int, err error) {
	if f.file == nil {
		return 0, io.EOF
	}
	if page, ok := f.pages[at/f.page+1]; ok {
		if n = copy(p, page[at%f.page:]); n < len(p) {
			return n, io.EOF
		}
		return n, nil
	}
	if place, ok := f.moved[at/f.page+1]; ok {
		if n, err = f.log.ReadAt(p, place+at%f.page); diskFailed(err) {
			f.failed.disk(err)
			return 0, sqlite3.IOERR_READ
		}
		return n, err
	}
	n, err = f.file.ReadAt(p, at)
	if diskFailed(err) {
		return f.unread(p, at, err)
	}
	// SQLite takes a page of zeros for the contents of a large value, so a
	// page that is gone has to be an error. Without the first page, SQLite
	// says itself that this is no database, and Salvage gives it another one.
	if f.database && at >= f.page && (n < len(p) || isUnreadable(p, at)) {
		return 0, sqlite3.CORRUPT
	}
	return n, err
}

// unread notes the error of the disk. An error for the first page, or for a frame
// of the log, would end the work of SQLite with the file. SQLite begins with a read
// of each whole frame. So it gets what a damaged file has there: a first page that
// is none, which Salvage replaces, or a frame at which the log ends.
func (f *readOnlyFile) unread(p []byte, at int64, err error) (int, error) {
	f.failed.disk(err)
	const header = walHeader - frameHeader
	frame := frameHeader + f.page
	if f.database && at < f.page {
		return copy(p, unreadableBlock[at:]), nil
	}
	if !f.database && (at == 0 || int64(len(p)) == frame && (at-header)%frame == 0) {
		f.failed.log = true
		clear(p)
		return len(p), nil
	}
	return 0, sqlite3.IOERR_READ
}

func (f *readOnlyFile) Close() error {
	if f.file == nil {
		return nil
	}
	if f.log != nil {
		return errors.Join(f.log.Close(), f.file.Close())
	}
	return f.file.Close()
}

func (f *readOnlyFile) WriteAt([]byte, int64) (int, error)              { return 0, sqlite3.READONLY }
func (f *readOnlyFile) Truncate(int64) error                            { return sqlite3.READONLY }
func (f *readOnlyFile) Sync(vfs.SyncFlag) error                         { return nil }
func (f *readOnlyFile) Size() (int64, error)                            { return f.size, nil }
func (f *readOnlyFile) Lock(vfs.LockLevel) error                        { return nil }
func (f *readOnlyFile) Unlock(vfs.LockLevel) error                      { return nil }
func (f *readOnlyFile) CheckReservedLock() (bool, error)                { return false, nil }
func (f *readOnlyFile) SectorSize() int                                 { return 0 }
func (f *readOnlyFile) DeviceCharacteristics() vfs.DeviceCharacteristic { return 0 }

// newSchemaPages gives the pages that a new copy with this schema has for
// its list of tables. They fit another file when the same release made it
// with the same schema, because SQLite then put each table on the same
// page. When they do not fit, no checksum matches and nothing is taken.
func newSchemaPages(ctx context.Context, schema *Schema, page pageSize) (map[int64][]byte, error) {
	c, err := sqlite3.Open(":memory:")
	if err != nil {
		return nil, err
	}
	if err := setPageSize(c, page); err != nil {
		return nil, errors.Join(err, c.Close())
	}
	fresh := &conn{c: c, stmts: map[string]*sqlite3.Stmt{}}
	image, err := func() ([]byte, error) {
		if err := applySchema(ctx, fresh, schema, false); err != nil {
			return nil, err
		}
		return serdes.Serialize(c, "main")
	}()
	if err := errors.Join(err, fresh.close()); err != nil {
		return nil, fmt.Errorf("making a new copy in memory: %w", err)
	}
	pages := map[int64][]byte{}
	collectTree(image, page, 1, pages)
	first := pages[1]
	first[18], first[19] = 2, 2 // The file has a write-ahead log.
	// SQLite takes the size of the file when these two numbers differ.
	binary.BigEndian.PutUint32(first[24:], 1)
	binary.BigEndian.PutUint32(first[92:], 0)
	return pages, nil
}

// collectTree adds a table's pages, with the overflow pages of its rows.
// The image comes from SQLite in this process, so it is well formed.
func collectTree(image []byte, size pageSize, number int64, pages map[int64][]byte) {
	at := func(number int64) []byte { return image[(number-1)*int64(size) : number*int64(size)] }
	page := at(number)
	pages[number] = page
	header := 0
	if number == 1 {
		header = 100
	}
	const leaf, interior = 13, 5
	cells := int(binary.BigEndian.Uint16(page[header+3:]))
	pointers := header + 8
	if page[header] == interior {
		pointers = header + 12
		collectTree(image, size, int64(binary.BigEndian.Uint32(page[header+8:])), pages)
	}
	for i := range cells {
		cell := page[binary.BigEndian.Uint16(page[pointers+2*i:]):]
		if page[header] == interior {
			collectTree(image, size, int64(binary.BigEndian.Uint32(cell)), pages)
			continue
		}
		row, n := sqliteVarint(cell)
		_, m := sqliteVarint(cell[n:])
		local := localPayload(row, int(size))
		if local == row {
			continue
		}
		next := int64(binary.BigEndian.Uint32(cell[n+m+local:]))
		for next != 0 {
			pages[next] = at(next)
			next = int64(binary.BigEndian.Uint32(pages[next]))
		}
	}
}

// localPayload is how much of a row is on the leaf page of a table. The
// rule is in the section "B-tree Pages" of the file format of SQLite.
func localPayload(size, page int) int {
	most, least := page-35, (page-12)*32/255-23
	if size <= most {
		return size
	}
	if k := least + (size-least)%(page-4); k <= most {
		return k
	}
	return least
}

// sqliteVarint reads a number, high bits first. The sizes and the row IDs here
// are far below the numbers that need the other form of the ninth byte.
func sqliteVarint(b []byte) (value, length int) {
	for {
		value = value<<7 | int(b[length]&0x7f)
		length++
		if b[length-1] < 0x80 {
			return value, length
		}
	}
}
