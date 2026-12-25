package main

// catalogquery.go is the read side of the catalog: the shapes in which the
// readers take the rows of a query. The prune reads the ids a walk did not
// mark through this side. A reader gets one row at a time and never the
// whole result set.

import (
	"context"
	"strings"
)

// LibraryKeys reads the sorted set of libraries this agent's own
// catalog holds rows for. It is the departure signal in plan 21: a
// survivor whose set no longer names a departed library has applied
// the deletes. The set needs no LIMIT, because it is bounded by the
// namespace's count of Libraries and not by its count of rows.
//
// A UNION rather than six reads, because UNION drops the duplicates,
// so one request answers the whole set, and every branch reads only
// the library-leading primary key its table already has.
func (c *Catalog) LibraryKeys(ctx context.Context) ([]string, error) {
	return c.queryStrings(ctx, libraryKeysSQL(), nil)
}

// libraryKeysSQL builds the read from the same table list the sweep
// deletes from, so a table added to the schema reaches both.
func libraryKeysSQL() string {
	branches := make([]string, len(catalogTables))
	for i, table := range catalogTables {
		branches[i] = `SELECT library FROM ` + table
	}
	return strings.Join(branches, " UNION ") + ` ORDER BY 1`
}

// queryStrings runs a read query and returns the first column of every
// row as a string. Every caller's query bounds its own answer, by a
// LIMIT or by a set that is small by nature, so the slice never holds
// a whole table.
func (c *Catalog) queryStrings(ctx context.Context, sql string, params []any) ([]string, error) {
	var out []string
	err := c.stream(ctx, sql, params, func(cells []any) error {
		if len(cells) == 0 {
			return nil
		}
		if value, ok := cells[0].(string); ok {
			out = append(out, value)
		}
		return nil
	})
	return out, err
}

// queryInt runs a read query and returns the first column of the first
// row as an integer, or zero where the query returned no row.
func (c *Catalog) queryInt(ctx context.Context, sql string, params []any) (int, error) {
	value := 0
	found := false
	err := c.stream(ctx, sql, params, func(cells []any) error {
		if found || len(cells) == 0 {
			return nil
		}
		if number, ok := cellWhole(cells[0]); ok {
			value = int(number)
			found = true
		}
		return nil
	})
	return value, err
}

// stream runs one read statement and calls onRow for every row of its
// answer, one at a time.
func (c *Catalog) stream(ctx context.Context, sql string, params []any, onRow func(cells []any) error) error {
	return c.streamColumns(ctx, sql, params, nil, onRow)
}

// streamColumns is stream with the query's column names, which arrive
// before the first row. onColumns is nil for a caller that reads its cells by
// position.
func (c *Catalog) streamColumns(ctx context.Context, sql string, params []any,
	onColumns func(columns []string), onRow func(cells []any) error) error {
	_, err := c.copy.query(ctx, statement{sql: sql, params: params}, onColumns, onRow)
	return err
}

// subscribe follows the answer of one read, as storeCopy says.
func (c *Catalog) subscribe(ctx context.Context, sql string, params []any,
	onReady func(), onRow func(columns []string, cells []any, deleted bool)) error {
	return c.copy.subscribe(ctx, statement{sql: sql, params: params}, onReady, onRow)
}

// Reads how many titles the catalog holds for this library: the movie
// rows, the series rows, and the franchise rows, which are the folders a
// walk reads, and never the episodes under a series.
func (c *Catalog) countTitles(ctx context.Context, library string) (int, error) {
	return c.queryInt(ctx, `SELECT `+
		`(SELECT count(*) FROM movies WHERE library = ?) + `+
		`(SELECT count(*) FROM series WHERE library = ?) + `+
		`(SELECT count(*) FROM franchises WHERE library = ?)`,
		[]any{library, library, library})
}

// namedRows runs a read query and returns each row as a map from column name
// to cell. Every caller's query bounds its own answer, as queryStrings says.
func (c *Catalog) namedRows(ctx context.Context, sql string, params []any) ([]map[string]any, error) {
	var columns []string
	var rows []map[string]any
	err := c.streamColumns(ctx, sql, params, func(named []string) { columns = named },
		func(cells []any) error {
			row := make(map[string]any, len(columns))
			for at, column := range columns {
				if at < len(cells) {
					row[column] = cells[at]
				}
			}
			rows = append(rows, row)
			return nil
		})
	return rows, err
}
