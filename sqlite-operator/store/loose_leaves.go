package store

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
)

// The kinds of a page of a tree, as the file format of SQLite numbers them. The
// tree of a table with row IDs has rows in its leaves only. Every other tree has
// entries on each page.
const (
	indexInterior = 2
	tableInterior = 5
	indexLeaf     = 10
	tableLeaf     = 13
)

var errNoWay = errors.New("a page above its rows is damaged, so only rows with a checksum are taken from the pages below it")

// tree is a table or an index, as far as its root leads.
type tree struct {
	name   string
	root   int64
	broken bool
	pages  []int64
}

// looseLeaves takes rows from pages that no tree reaches any more. When a page
// above the leaves is damaged, SQLite finds none of the leaves below it, and in a
// small table those are all the rows. Nothing in a leaf says which table it is of.
// So each leaf gets the place of the root in turn, and SQLite reads a table of one
// page.
//
// Such a page can also be one that a table had earlier. Its rows are then older
// versions, or next to a version of another commit. So only a checksum proves a
// row here. It has the name of the table, the key, and the version in it.
func (s *salvage) looseLeaves(dir string, log brokenLog) error {
	var pages map[int64][]byte
	if s.found.GuessedSchema && s.into == nil {
		return nil
	}
	if s.found.GuessedSchema {
		var err error
		if pages, err = newSchemaPages(s.ctx, s.schema, log.page); err != nil {
			return err
		}
	}
	view, file, err := flatView(dir, log, pages, &s.failed)
	if err != nil {
		return err
	}
	defer file.Close()
	if s.from, err = openDamaged(s.ctx, view); err != nil {
		return err
	}
	return errors.Join(s.readLoose(view, file, log), s.flush(), s.from.close())
}

// flatView shows SQLite the database with some pages of the log in their places, and
// no log. Other pages can replace those, and file reads the same.
func flatView(dir string, log brokenLog, pages map[int64][]byte, failed *unread) (view readOnlyVFS, file *readOnlyFile, err error) {
	view = readOnlyVFS{dir: dir, page: log.page, flat: true, moved: log.later, log: log.path, pages: map[int64][]byte{}, failed: failed}
	maps.Copy(view.pages, pages)
	opened, _, err := view.Open(FileName, vfs.OPEN_MAIN_DB)
	if err != nil {
		return view, nil, err
	}
	file = opened.(*readOnlyFile)
	view.pages[1] = withoutLog(readPage(file, 1), view.page)
	return view, file, nil
}

// putter gives a function that puts another page in the place of a root, or its own for 0. A
// connection drops the pages that it has when the counter in the first page changed.
func (v readOnlyVFS) putter(file *readOnlyFile) func(t *tree, page int64) {
	originals := maps.Clone(v.pages)
	return func(t *tree, page int64) {
		if delete(v.pages, t.root); originals[t.root] != nil {
			v.pages[t.root] = originals[t.root]
		}
		if page > 0 { // It can be the root itself.
			v.pages[t.root] = asLeaf(readPage(file, page), v.page)
		}
		first := v.pages[1]
		binary.BigEndian.PutUint32(first[24:], binary.BigEndian.Uint32(first[24:])+1)
	}
}

func (s *salvage) readLoose(view readOnlyVFS, file *readOnlyFile, log brokenLog) error {
	trees, loose, err := s.trees(file)
	if err != nil {
		return err
	}
	put := view.putter(file)
	before := s.found.Rows
	defer func() { s.ofTable = false }()
	tables := prepareTables(s.schema)
	for _, t := range tables {
		rows, versions := trees[t.Name], trees[shadowName(t.Name)]
		if rows == nil || versions == nil {
			continue
		}
		leavesOf := func(of *tree, hasRowID bool, least, most int) []int64 {
			loose := loose
			if s.regains {
				return s.laterLeaves(file, log, of, loose, hasRowID, least, most)
			}
			if !of.broken {
				// An older page above can lead to its leaves, and not to a later one.
				loose = slices.DeleteFunc(slices.Clone(loose), func(page int64) bool {
					place, isLater := log.later[page]
					return !isLater || place == log.pages[page] || !s.failed.log
				})
				if len(loose) == 0 {
					return nil
				}
			}
			// A damaged page also hides the entry next to it on the page above.
			above := slices.DeleteFunc(slices.Clone(of.pages), func(page int64) bool {
				contents := readPage(file, page)
				return contents == nil || contents[0] != indexInterior
			})
			return slices.DeleteFunc(slices.Concat(loose, above), func(page int64) bool {
				columns := columnsIn(readPage(file, page), hasRowID)
				return columns < least || columns > most
			})
		}
		// An older row has fewer columns than its table has now.
		some := leavesOf(rows, !t.WithoutRowID, 1, len(t.Key)+len(t.Columns))
		others := leavesOf(versions, shadowHasRowID(t.Table), len(t.Key)+versionColumns, len(t.Key)+versionColumns)
		if !s.regains && (rows.broken || versions.broken) {
			s.problem("reading table "+quote(t.Name), errNoWay)
		}
		table := newSalvageTable(t)
		// putRows also notes whether these are surely rows of this table. Its own tree says
		// that, and so does a page of a later commit when no other table has such rows.
		only := s.failed.log && isOnlyForm(file, trees, tables, t)
		putRows := func(page int64) {
			put(rows, page)
			_, isLater := log.later[page]
			s.ofTable = s.failed.log && (page == 0 || slices.Contains(rows.pages, page)) ||
				only && isLater && columnsIn(readPage(file, page), true) == len(t.Key)+len(t.Columns)
		}
		putVersions := func(page int64) {
			put(versions, page)
			s.ofVersions = page == 0 || slices.Contains(versions.pages, page)
		}
		// The indexes find the other half of most rows, and need no memory.
		s.loose = true
		if table.ofRows != nil {
			for _, page := range some {
				putRows(page)
				if err := s.scan(table, *table.ofRows); err != nil {
					return err
				}
			}
		}
		putRows(0)
		if table.ofVersions != nil {
			for _, page := range others {
				putVersions(page)
				if err := s.scan(table, *table.ofVersions); err != nil {
					return err
				}
			}
		}
		putVersions(0)
		s.loose = false
		if err := s.halves(table, others, some, func(version, row int64) {
			putVersions(version)
			putRows(row)
		}); err != nil {
			return err
		}
	}
	if found := s.found.Rows - before; found > 0 && !s.regains {
		s.problem("reading the indexes", fmt.Errorf("they do not lead to %d rows, which came back without them", found))
	}
	return nil
}

// laterLeaves are the pages of the later commits that belong to a tree, and those that no
// tree reaches and that can be its own.
func (s *salvage) laterLeaves(file *readOnlyFile, log brokenLog, of *tree, loose []int64, hasRowID bool, least, most int) (leaves []int64) {
	for _, page := range slices.Concat(of.pages, loose) {
		if _, isLater := log.later[page]; !isLater {
			continue
		}
		if columns := columnsIn(readPage(file, page), hasRowID); columns >= least && columns <= most {
			leaves = append(leaves, page)
		}
	}
	return leaves
}

// isOnlyForm is whether no other tree has pages like those of the rows of a table. Every
// index has entries like the rows of a table WITHOUT ROWID.
func isOnlyForm(file *readOnlyFile, trees map[string]*tree, tables map[string]*table, t *table) bool {
	if t.WithoutRowID {
		return false
	}
	columns, others := len(t.Key)+len(t.Columns), maps.Clone(trees)
	for _, other := range tables {
		delete(others, other.Name)
		delete(others, shadowName(other.Name))
		if other.Name != t.Name && !other.WithoutRowID && len(other.Key)+len(other.Columns) == columns ||
			shadowHasRowID(other.Table) && len(other.Key)+versionColumns == columns {
			return false
		}
	}
	for _, other := range others { // Those of the agent.
		if slices.ContainsFunc(other.pages, func(page int64) bool { return page > 1 && columnsIn(readPage(file, page), true) == columns }) {
			return false
		}
	}
	return true
}

// trees follows each root, and gives the pages with rows that none leads to.
func (s *salvage) trees(file *readOnlyFile) (map[string]*tree, []int64, error) {
	all := map[string]*tree{}
	problem, err := s.from.attempt(s.ctx, func() (error, error) {
		return each(s.from.c, func(row *sqlite3.Stmt) error {
			t := &tree{name: row.ColumnText(0), root: row.ColumnInt64(1)}
			all[t.name] = t
			return nil
		}, `SELECT name, rootpage FROM sqlite_schema WHERE rootpage > 1 UNION ALL SELECT 'sqlite_schema', 1`), nil
	})
	s.problem("listing the tables", problem)
	if err != nil {
		return nil, nil, err
	}
	size, err := file.Size()
	if err != nil {
		return nil, nil, err
	}
	owners := make([]*tree, size/file.page+1)
	for _, t := range all {
		t.follow(file, owners)
	}
	var loose []int64
	for page := int64(2); page < int64(len(owners)) && s.ctx.Err() == nil; page++ {
		if owners[page] == nil && isPageOfTree(readPage(file, page), 0) {
			loose = append(loose, page)
		}
	}
	return all, loose, nil
}

// follow marks the pages of a tree. Two trees that lead to one page are both
// broken, because nothing shows which one is wrong.
func (t *tree) follow(file *readOnlyFile, owners []*tree) {
	for next := []int64{t.root}; len(next) > 0; {
		number := next[len(next)-1]
		next = next[:len(next)-1]
		if number < 1 || number >= int64(len(owners)) {
			t.broken = true
			continue
		}
		if other := owners[number]; other != nil {
			t.broken, other.broken = true, true
			continue
		}
		page, header := readPage(file, number), 0
		if number == 1 {
			header = 100
		}
		if !isPageOfTree(page, header) {
			t.broken = true
			continue
		}
		owners[number] = t
		t.pages = append(t.pages, number)
		if kind := page[header]; kind == indexLeaf || kind == tableLeaf {
			continue
		}
		next = append(next, int64(binary.BigEndian.Uint32(page[header+8:])))
		for i := range int(binary.BigEndian.Uint16(page[header+3:])) {
			next = append(next, int64(binary.BigEndian.Uint32(page[binary.BigEndian.Uint16(page[header+12+2*i:]):])))
		}
	}
}

// readPage gives nil for a page that the file does not have.
func readPage(file *readOnlyFile, number int64) []byte {
	page := make([]byte, file.page)
	if n, err := file.ReadAt(page, (number-1)*file.page); err != nil || n < len(page) {
		return nil
	}
	return page
}

// isPageOfTree is whether a page has the form of one, with its cells inside it.
func isPageOfTree(page []byte, header int) bool {
	if page == nil {
		return false
	}
	pointers := header + 8
	switch page[header] {
	case indexInterior, tableInterior:
		pointers += 4
	case indexLeaf, tableLeaf:
	default:
		return false
	}
	cells := int(binary.BigEndian.Uint16(page[header+3:]))
	if cells > pageSize(len(page)).mostCells() {
		return false
	}
	for i := range cells {
		if at := int(binary.BigEndian.Uint16(page[pointers+2*i:])); at < pointers+2*cells || at > len(page)-4 {
			return false
		}
	}
	return true
}

// columnsIn is how many columns the first row of a page has, and 0 when the page
// has no rows of this kind of table.
func columnsIn(page []byte, hasRowID bool) (columns int) {
	if page == nil || hasRowID != (page[0] == tableLeaf) || page[0] == tableInterior || binary.BigEndian.Uint16(page[3:]) == 0 {
		return 0
	}
	page = asLeaf(page, 0)
	row := page[binary.BigEndian.Uint16(page[8:]):]
	if len(row) < 32 {
		row = append(slices.Clone(row), make([]byte, 32)...) // A number has 9 bytes at most.
	}
	number := func() (value int) {
		for n := range 9 {
			value = value<<7 | int(row[n]&0x7f)
			if row[n] < 0x80 || n == 8 {
				row = row[n+1:]
				break
			}
		}
		return value
	}
	number() // the size of the row
	if hasRowID {
		number()
	}
	start := len(row)
	header := number()
	for start-len(row) < header && len(row) >= 9 {
		number()
		columns++
	}
	return columns
}

// asLeaf makes a leaf of a page above the leaves of an index, whose entries begin
// with the number of the page below.
func asLeaf(page []byte, size pageSize) []byte {
	if page == nil {
		return make([]byte, size) // The disk gave it earlier, and SQLite finds no page here.
	}
	if page[0] != indexInterior {
		return page
	}
	leaf := slices.Clone(page)
	leaf[0] = indexLeaf
	for i := range int(binary.BigEndian.Uint16(page[3:])) {
		binary.BigEndian.PutUint16(leaf[8+2*i:], binary.BigEndian.Uint16(page[12+2*i:])+4)
	}
	return leaf
}

// withoutLog makes the first page that of a file without a write-ahead log.
// Otherwise, SQLite would not look for a change of the file. It takes the size of
// the file when the two counters differ.
func withoutLog(first []byte, size pageSize) []byte {
	if first == nil {
		first = make([]byte, size)
	}
	first[18], first[19] = 1, 1
	binary.BigEndian.PutUint32(first[24:], binary.BigEndian.Uint32(first[92:])+1)
	return first
}
