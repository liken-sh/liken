package store

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ncruces/go-sqlite3"
)

// DefaultPageSize is what SQLite gives a new file.
const DefaultPageSize = 4096

// unstatedPageSize is what a new file gets when Options do not say it. The tests have
// another one.
var unstatedPageSize pageSize = DefaultPageSize

// pageSize is how many bytes a page has. SQLite writes it into the header of the
// database, and of the log. It says nothing about the blocks of the disk, for which see
// blockSize: a small page shares its block with others, and all of them go bad together.
type pageSize int64

// frame is a page in the log, with its header.
func (p pageSize) frame() int64 { return frameHeader + int64(p) }

// frameAt is where a frame begins, counted from 0.
func (p pageSize) frameAt(number int64) int64 {
	return walHeader - frameHeader + number*p.frame()
}

// mostCells is how many cells of 4 bytes, each with its pointer of 2, fit after the 8
// bytes of a page's header.
func (p pageSize) mostCells() int { return int(p-8) / 6 }

// setPageSize is for a database that has no page yet, and before its write-ahead log.
func setPageSize(c *sqlite3.Conn, page pageSize) error {
	return c.Exec(fmt.Sprintf(`PRAGMA page_size = %d`, page))
}

func isPageSize(size int64) bool { return size >= 512 && size <= 65536 && size&(size-1) == 0 }

// PageSizeOf is what the pages of the file in dir have, also when the file is damaged.
func PageSizeOf(dir string) int { return int(pageSizeIn(dir)) }

// pageSizeIn is for the files in dir, which can be damaged. The header of the log has a
// checksum, so it counts first. When neither header says it, the pages do.
func pageSizeIn(dir string) pageSize {
	return pageSizeWith(filepath.Join(dir, FileName), filepath.Join(dir, FileName+"-wal"))
}

func pageSizeWith(database, log string) pageSize {
	if size, ok := pageSizeOfLog(headerOf(log, walHeader-frameHeader)); ok {
		return size
	}
	header := headerOf(database, 100)
	if len(header) == 100 && string(header[:15]) == "SQLite format 3" {
		size := int64(binary.BigEndian.Uint16(header[16:]))
		if size == 1 {
			size = 65536
		}
		if isPageSize(size) {
			return pageSize(size)
		}
	}
	return pageSizeByPages(database)
}

func pageSizeOfLog(header []byte) (pageSize, bool) {
	if len(header) < walHeader-frameHeader || binary.BigEndian.Uint32(header) != littleEndianLog {
		return 0, false
	}
	var sum logSum
	sum.add(header[:24])
	size := int64(binary.BigEndian.Uint32(header[8:]))
	return pageSize(size), sum.is(header[24:]) && isPageSize(size)
}

// headerOf is nil when the file or the disk does not give it.
func headerOf(path string, size int) []byte {
	f, err := openRegular(path, os.O_RDONLY)
	if err != nil {
		return nil
	}
	defer f.Close()
	header := make([]byte, size)
	if n, err := (keptFile{f}).ReadAt(header, 0); n < size || err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	return header
}

// pageSizeByPages looks for pages that begin where one of twice the size does not. Every
// page of a table or an index has a header whose numbers have to fit each other, which the
// inside of a larger page has only by chance. The inside of a large value has a page too,
// but no such header, so only the two kinds of places count.
func pageSizeByPages(database string) pageSize {
	f, err := openRegular(database, os.O_RDONLY)
	if err != nil {
		return DefaultPageSize
	}
	defer f.Close()
	const looked = 2000
	for size := pageSize(1024); size < DefaultPageSize; size *= 2 {
		page := make([]byte, size)
		var between, larger int // pages of a tree, by where they begin
		for before := range int64(looked) {
			n, err := (keptFile{f}).ReadAt(page, before*int64(size))
			if errors.Is(err, io.EOF) && n < len(page) {
				break
			}
			switch {
			case err != nil || binary.BigEndian.Uint16(page[3:]) == 0 || !isPageOfTree(page, 0):
			case before%2 == 1:
				between++
			default:
				larger++
			}
		}
		if between > 0 && between >= larger/4 {
			return size
		}
	}
	return DefaultPageSize
}
