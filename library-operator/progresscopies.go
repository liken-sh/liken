package main

// progresscopies.go reads one copy of the progress store for a comparison. A
// copy is the address of a Corrosion agent, a SQLite file of Corrosion or of
// sqlite-operator, such as a backup, or the volume of a Database. It writes
// nothing beside a file, not even the -shm file that SQLite makes by itself.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// progressCopy is everything that a comparison needs of one copy.
type progressCopy struct {
	// Whether the copy has the change records of Corrosion.
	corrosion bool
	tables    map[string]map[string]*progressCopyRow
	// What is wrong with the copy itself. A copy with a fault proves nothing.
	faults []progressFault
	// Tables and columns of the schema that the copy does not have.
	lacks []string
	// The agent that has this copy, and nothing in a backup of Corrosion.
	site string
	// How many changes of other agents the agent knows of and does not have.
	awaited int64
	// Whether each cell has its origin, and the newest version that the copy has
	// of each agent. Only a repair reads them.
	origins bool
	reached map[string]int64
}

// progressCopyRow is what a copy knows of one key.
type progressCopyRow struct {
	live bool
	// The compared columns of a live row, each through quote().
	text string
	// The causal length and the cells of Corrosion. The length is 0 for a key
	// without a change record, and it is even for a deleted row.
	length int64
	cells  map[string]progressCell
	// The versions of the cells as the copy answered them, until check.
	versions string
}

type progressCell struct {
	version int64
	value   string
	origin  cellOrigin
}

// cellOrigin is the place of a cell in the history of the agent that wrote it.
type cellOrigin struct {
	site           string
	dbVersion, seq int64
	stamp          string
}

type progressFault struct {
	table, key, what string
}

func (c *progressCopy) row(table, key string) *progressCopyRow {
	row := c.tables[table][key]
	if row == nil {
		row = &progressCopyRow{cells: map[string]progressCell{}}
		c.tables[table][key] = row
	}
	return row
}

func (c *progressCopy) fault(table, key, what string) {
	c.faults = append(c.faults, progressFault{table: table, key: key, what: what})
}

// copyRead runs one read of a copy.
type copyRead func(ctx context.Context, sql string, row func(cells []any) error) error

// readProgressCopy reads the copy that a person named.
func readProgressCopy(ctx context.Context, named string, origins bool) (*progressCopy, error) {
	if strings.HasPrefix(named, "http://") {
		agent := newProgressStore(strings.TrimSuffix(named, "/"), defaultProgressClient()).copy
		return collectProgress(ctx, origins, func(ctx context.Context, text string, row func(cells []any) error) error {
			_, err := agent.query(ctx, statement{sql: text}, nil, row)
			return pathless(err)
		})
	}
	// The log of a file is beside the file itself, and not beside a link to it.
	path, err := filepath.EvalSymlinks(named)
	if err != nil {
		return nil, pathless(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, pathless(err)
	}
	if info.IsDir() {
		// SQLite makes this file when it is not there.
		file := filepath.Join(path, storeFileName)
		if _, err := os.Stat(file + "-shm"); err != nil {
			return nil, errors.New("no agent has a Database open in this directory; name the file in it")
		}
		return readProgressFile(ctx, file, "", origins)
	}
	return readQuietFile(ctx, path, origins)
}

// pathless is an error without a path or an address in it, because a report can
// be shown to others.
func pathless(err error) error {
	if at, ok := errors.AsType[*net.DNSError](err); ok {
		return errors.New("looking up the host: " + at.Err)
	}
	if at, ok := errors.AsType[*net.OpError](err); ok {
		return fmt.Errorf("%s: %w", at.Op, at.Err)
	}
	if at, ok := errors.AsType[*url.Error](err); ok {
		return at.Err
	}
	if at, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("%s: %w", at.Op, at.Err)
	}
	return err
}

// readQuietFile reads a file that nobody writes. SQLite is told that the file
// never changes, because it would otherwise make files beside it. It then does
// not read the log beside the file, so a log with rows is an error.
func readQuietFile(ctx context.Context, path string, origins bool) (*progressCopy, error) {
	before, err := stateOfQuiet(path)
	if err != nil {
		return nil, pathless(err)
	}
	if before.log > 0 {
		return nil, errors.New("the newest rows are in the -wal file beside it; copy both files to another directory" +
			` and run "PRAGMA wal_checkpoint(TRUNCATE)" on the copy with sqlite3, or name the address of the agent`)
	}
	made, err := readProgressFile(ctx, path, "&immutable=1", origins)
	if err != nil {
		return nil, err
	}
	after, err := stateOfQuiet(path)
	if err != nil {
		return nil, pathless(err)
	}
	if before != after {
		return nil, errors.New("a program wrote to the file during the read; name the address of its agent, or a backup")
	}
	return made, nil
}

type quietFile struct {
	size, log         int64
	changed, logMoved time.Time
}

func stateOfQuiet(path string) (quietFile, error) {
	file, err := os.Stat(path)
	if err != nil {
		return quietFile{}, err
	}
	// A journal is a change that SQLite must take back before anybody reads.
	if journal, err := os.Stat(path + "-journal"); err == nil && journal.Size() > 0 {
		return quietFile{}, errors.New("the file has the journal of a change that did not end")
	}
	state := quietFile{size: file.Size(), changed: file.ModTime()}
	log, err := os.Stat(path + "-wal")
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return quietFile{}, err
	}
	state.log, state.logMoved = log.Size(), log.ModTime()
	return state, nil
}

func readProgressFile(ctx context.Context, path, setting string, origins bool) (*progressCopy, error) {
	address := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(),
		RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=temp_store(2)&_pragma=busy_timeout(30000)" + setting}).String()
	db := sql.OpenDB(fileConnector{address: address})
	defer db.Close()
	made, err := collectProgress(ctx, origins, func(ctx context.Context, text string, row func(cells []any) error) error {
		return eachRow(ctx, db, statement{sql: text}, nil, row)
	})
	if err != nil {
		return nil, err
	}
	sound := false
	if err := eachRow(ctx, db, statement{sql: `PRAGMA integrity_check(1)`}, nil, func(cells []any) error {
		sound = cells[0] == "ok"
		return nil
	}); err != nil {
		return nil, err
	}
	if !sound {
		made.fault("", "", "SQLite finds damage in the file")
	}
	return made, nil
}

// The kinds of rows in the one answer of collectProgress.
const (
	copyLiveRow = "row"
	copyCells   = "cells"
	copyDropped = "dropped"
	copyCutText = "cut"
	copySite    = "site"
	copyAwaited = "awaited"
	copyReached = "reached"
)

// collectProgress reads all tables with one statement, so that they are from
// one moment also when a program writes the copy.
func collectProgress(ctx context.Context, origins bool, read copyRead) (*progressCopy, error) {
	held, err := columnsInCopy(ctx, read)
	if err != nil {
		return nil, err
	}
	made := &progressCopy{corrosion: held["crsql_site_id"] != nil, tables: map[string]map[string]*progressCopyRow{},
		origins: origins, reached: map[string]int64{}}
	if !made.corrosion && held["liken_state"] == nil {
		return nil, errors.New("this is no copy of a store: it has the tables of neither Corrosion nor sqlite-operator")
	}
	var parts []string
	for _, shape := range progressShapes {
		made.tables[shape.table] = map[string]*progressCopyRow{}
		columns := held[shape.table]
		if columns == nil {
			made.lacks = append(made.lacks, shape.table)
			continue
		}
		for _, column := range shape.columns {
			if columns[column.name] {
				delete(columns, column.name)
				continue
			}
			if column.name != droppedProgressColumn {
				made.lacks = append(made.lacks, shape.table+"."+column.name)
			}
		}
		for name := range columns {
			made.fault(shape.table, "", "this release does not know the column "+name)
		}
		parts = append(parts, shape.reads(made, held[shape.table+"__crsql_clock"] != nil)...)
	}
	if len(parts) == 0 {
		return nil, errors.New("the copy has none of the tables of the progress store")
	}
	for _, table := range slices.Sorted(maps.Keys(held)) {
		if !knownTable(table) {
			made.fault("", "", "this release does not know the table "+table)
		}
	}
	parts = append(parts, made.readsOfAgent(held)...)
	if err := read(ctx, strings.Join(parts, "\nUNION ALL\n"), made.take); err != nil {
		return nil, err
	}
	for _, shape := range progressShapes {
		for _, row := range made.tables[shape.table] {
			if err := shape.fillCells(row); err != nil {
				return nil, err
			}
		}
	}
	made.check()
	return made, nil
}

// knownTable says whether a table is one of the store or of a program that
// keeps it.
func knownTable(table string) bool {
	for _, keeper := range []string{"sqlite_", "crsql_", "__corro_", "liken_"} {
		if strings.HasPrefix(table, keeper) {
			return true
		}
	}
	return slices.ContainsFunc(progressShapes, func(shape progressShape) bool {
		return table == shape.table || table == shape.table+"__crsql_clock" || table == shape.table+"__crsql_pks"
	})
}

// readsOfAgent are the parts of the one statement about the agent of a copy.
func (c *progressCopy) readsOfAgent(held map[string]map[string]bool) []string {
	if !c.corrosion {
		return []string{`SELECT '` + copySite + `', '', '', CAST(site AS TEXT), 0 FROM liken_state`}
	}
	parts := []string{`SELECT '` + copySite + `', '', '', lower(substr(hex(site_id), 1, 8)), 0 FROM crsql_site_id WHERE ordinal = 0`}
	if held["__corro_bookkeeping_gaps"] != nil {
		parts = append(parts, `SELECT '`+copyAwaited+`', '', '', '', COALESCE(SUM(end - start + 1), 0) FROM __corro_bookkeeping_gaps`)
	}
	if c.origins {
		parts = append(parts, `SELECT '`+copyReached+`', '', hex(site_id), '', db_version FROM crsql_db_versions`)
	}
	if held["__corro_seq_bookkeeping"] != nil {
		parts = append(parts, `SELECT '`+copyAwaited+`', '', '', '', COUNT(*) FROM (SELECT DISTINCT site_id, db_version FROM __corro_seq_bookkeeping)`)
	}
	return parts
}

// columnsInCopy answers the columns of each table in the copy.
func columnsInCopy(ctx context.Context, read copyRead) (map[string]map[string]bool, error) {
	held := map[string]map[string]bool{}
	err := read(ctx, `SELECT t.name, c.name FROM sqlite_schema AS t JOIN pragma_table_info(t.name) AS c WHERE t.type = 'table'`,
		func(cells []any) error {
			table, _ := cells[0].(string)
			column, _ := cells[1].(string)
			if held[table] == nil {
				held[table] = map[string]bool{}
			}
			held[table][column] = true
			return nil
		})
	return held, err
}

// reads are the parts of the one statement for a table. Each gives the kind,
// the table, the key, a text, and a number. The text of a row has its values.
// The text of its cells has the version of each column, and the number is the
// causal length: a key without a length of its own was never deleted, so its
// length is 1. Corrosion keeps the value of a cell only in the row.
//
// The cells of a row are one answer, because an agent on a small machine needs
// long for an answer with a line for each cell.
func (s progressShape) reads(from *progressCopy, clocked bool) []string {
	var texts, cut []string
	dropped := false
	for _, column := range s.columns {
		if column.name == droppedProgressColumn {
			dropped = true
			continue
		}
		if slices.Contains(from.lacks, s.table+"."+column.name) {
			texts = append(texts, `quote(`+column.fallback+`)`)
			continue
		}
		texts = append(texts, `quote(r."`+column.name+`")`)
		cut = append(cut, unreadableText(`r."`+column.name+`"`))
	}
	parts := []string{
		fmt.Sprintf(`SELECT '%s', '%s', %s, %s, 0 FROM "%s" AS r`,
			copyLiveRow, s.table, s.keyText("r"), strings.Join(texts, " || char(31) || "), s.table),
		fmt.Sprintf(`SELECT '%s', '%s', %s, '', 0 FROM "%s" AS r WHERE %s`,
			copyCutText, s.table, s.keyText("r"), s.table, strings.Join(cut, " OR ")),
	}
	if !from.corrosion {
		return parts
	}
	if dropped {
		parts = append(parts, fmt.Sprintf(`SELECT '%s', '%s', %s, '', 0 FROM "%s" AS r WHERE r."%s" <> ''`,
			copyDropped, s.table, s.keyText("r"), s.table, droppedProgressColumn))
	}
	if !clocked {
		return parts
	}
	// The key of a deleted row is in no other table.
	var keys []string
	for _, column := range s.columns {
		if column.key {
			keys = append(keys, unreadableText(`p."`+column.name+`"`))
		}
	}
	parts = append(parts, fmt.Sprintf(`SELECT '%s', '%s', %s, '', 0 FROM "%[2]s__crsql_pks" AS p WHERE %[4]s`,
		copyCutText, s.table, s.keyText("p"), strings.Join(keys, " OR ")))
	version := `c.col_version`
	if from.origins {
		version += ` || ' ' || c.db_version || ' ' || c.seq || ' ' || c.ts || ' ' ||
  COALESCE((SELECT hex(s.site_id) FROM crsql_site_id AS s WHERE s.ordinal = c.site_id), '')`
	}
	return append(parts, fmt.Sprintf(`SELECT '%s', '%s', CASE WHEN p.__crsql_key IS NULL THEN '' ELSE %s END,
  group_concat(c.col_name || ' ' || %s, char(31)), COALESCE(MAX(CASE WHEN c.col_name = '-1' THEN c.col_version END), 1)
FROM "%[2]s__crsql_clock" AS c LEFT JOIN "%[2]s__crsql_pks" AS p ON p.__crsql_key = c.key GROUP BY c.key`,
		copyCells, s.table, s.keyText("p"), version))
}

// unreadableText is SQL for a value that a comparison cannot take apart: quote()
// ends a text at a NUL, and char(31) separates the values of a row.
func unreadableText(column string) string {
	return `instr(CAST(` + column + ` AS BLOB), x'00') + instr(CAST(` + column + ` AS BLOB), x'1f') > 0`
}

func (c *progressCopy) take(cells []any) error {
	texts, err := cellTexts(cells[:4], 4)
	if err != nil {
		return err
	}
	kind, table, key, text, number := texts[0], texts[1], texts[2], texts[3], cellNumber(cells[4])
	switch kind {
	case copyLiveRow:
		row := c.row(table, key)
		row.live, row.text = true, text
	case copyCells:
		row := c.row(table, key)
		row.length, row.versions = number, text
	case copyDropped:
		c.fault(table, key, "the row has a value in the column "+droppedProgressColumn+", which a Database does not have")
	case copyCutText:
		c.fault(table, key, "a value has a NUL or a separator in it, and the row was not compared whole")
	case copySite:
		c.site = text
	case copyAwaited:
		c.awaited += number
	case copyReached:
		c.reached[key] = number
	}
	return nil
}

func cellTexts(cells []any, want int) ([]string, error) {
	if len(cells) != want {
		return nil, fmt.Errorf("%d cells, want %d", len(cells), want)
	}
	texts := make([]string, want)
	for at, cell := range cells {
		text, ok := cell.(string)
		if !ok {
			return nil, errors.New("a cell of the answer is no text")
		}
		texts[at] = text
	}
	return texts, nil
}

// fillCells reads the versions of a row, and takes the values from its text.
func (s progressShape) fillCells(row *progressCopyRow) error {
	if row.versions == "" {
		return nil
	}
	values := map[string]string{}
	texts := strings.Split(row.text, "\x1f")
	for at, column := range s.compared() {
		if row.live && at < len(texts) {
			values[column.name] = texts[at]
		}
	}
	for each := range strings.SplitSeq(row.versions, "\x1f") {
		parts := strings.Split(each, " ")
		numbers := make([]int64, 3)
		for at, part := range parts[1:min(len(parts), 4)] {
			number, err := strconv.ParseInt(part, 10, 64)
			if err != nil {
				return errors.New("a change record has no version")
			}
			numbers[at] = number
		}
		cell := progressCell{version: numbers[0], value: values[parts[0]]}
		if len(parts) == 6 {
			cell.origin = cellOrigin{dbVersion: numbers[1], seq: numbers[2], stamp: parts[4], site: parts[5]}
		}
		row.cells[parts[0]] = cell
	}
	row.versions = ""
	return nil
}

// check finds what the change records of Corrosion say otherwise than the
// tables. A column that a later release added has no record in an old row, and
// each copy then has the default.
func (c *progressCopy) check() {
	if !c.corrosion {
		return
	}
	for _, shape := range progressShapes {
		for key, row := range c.tables[shape.table] {
			switch {
			case key == "":
				c.fault(shape.table, key, "a change record names no row")
			case row.live && row.length == 0:
				c.fault(shape.table, key, "the row has no change record")
			case row.live && row.length%2 == 0:
				c.fault(shape.table, key, "the row is there, and its change record says that it was deleted")
			case !row.live && row.length%2 == 1:
				c.fault(shape.table, key, "the row is not there, and its change records say that it is")
			case row.live:
				c.checkCells(shape, key, row)
			}
		}
	}
}

func (c *progressCopy) checkCells(shape progressShape, key string, row *progressCopyRow) {
	values := strings.Split(row.text, "\x1f")
	for at, column := range shape.compared() {
		if _, recorded := row.cells[column.name]; recorded || column.key {
			continue
		}
		if at >= len(values) || values[at] != column.fallback {
			c.fault(shape.table, key, "the column "+column.name+" has a value and no change record")
		}
	}
}
