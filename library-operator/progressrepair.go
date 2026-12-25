package main

// progressrepair.go prints what one copy of Corrosion lacks, as the changes that
// the agents would have sent it. An agent does not ask for a change of a version
// that it believes to have, and a plain INSERT of the row would be a new change
// beside the old one, in every copy.

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

type lackedCell struct {
	origin cellOrigin
	sql    string
}

func (c *comparison) repair(at int, out, problems io.Writer) int {
	refuse := func(why string) int {
		fmt.Fprintln(problems, "no repair:", why)
		return copiesUnproven
	}
	for number, copied := range c.copies {
		switch {
		case !copied.corrosion:
			return refuse(fmt.Sprintf("copy %d is not of Corrosion", number+1))
		case len(copied.faults) > 0:
			return refuse(fmt.Sprintf("copy %d has a fault; compare without --repair first", number+1))
		}
	}
	union, conflicts := uniteProgress(c.copies)
	if len(conflicts) > 0 {
		return refuse("the copies have different values with one version; compare without --repair first")
	}
	target := c.copies[at]
	var cells []lackedCell
	for _, shape := range progressShapes {
		rows, early := 0, 0
		for key, wanted := range union.tables[shape.table] {
			held := target.tables[shape.table][key]
			if hasAllOf(held, wanted) {
				continue
			}
			source := c.wholeRow(shape.table, key, wanted)
			if source == nil || !source.hasWriters() {
				return refuse(fmt.Sprintf("no copy has a row of %s with all of its newest values and the agents that wrote them; repair the others from each other first", shape.table))
			}
			lacked, arrived := lackedCells(shape, key, source, held, target.reached)
			if !arrived {
				early++
				continue
			}
			rows++
			cells = append(cells, lacked...)
		}
		if rows > 0 {
			fmt.Fprintf(problems, "copy %d lacks changes of %s of %s\n", at+1, counted(rows, "row"), shape.table)
		}
		if early > 0 {
			fmt.Fprintf(problems, "%s of %s are left out, because their changes can still arrive\n", counted(early, "row"), shape.table)
		}
	}
	slices.SortFunc(cells, func(a, b lackedCell) int {
		return cmp.Or(cmp.Compare(a.origin.site, b.origin.site), cmp.Compare(a.origin.dbVersion, b.origin.dbVersion),
			cmp.Compare(a.origin.seq, b.origin.seq), cmp.Compare(a.sql, b.sql))
	})
	return printStatements(cells, out, problems)
}

// printStatements prints one list, with one statement in each line.
func printStatements(cells []lackedCell, out, problems io.Writer) int {
	lines := make([]string, len(cells))
	for at, cell := range cells {
		line := &strings.Builder{}
		text := json.NewEncoder(line)
		text.SetEscapeHTML(false)
		if err := text.Encode(cell.sql); err != nil {
			fmt.Fprintln(problems, err)
			return copiesUnproven
		}
		lines[at] = strings.TrimSuffix(line.String(), "\n")
	}
	if _, err := fmt.Fprintf(out, "[\n%s\n]\n", strings.Join(lines, ",\n")); err != nil {
		fmt.Fprintln(problems, err)
		return copiesUnproven
	}
	return copiesEqual
}

// hasAllOf says whether a row has every newest cell of the united one.
func hasAllOf(held, wanted *progressCopyRow) bool {
	if held == nil || held.length != wanted.length {
		return false
	}
	for name, cell := range wanted.cells {
		if held.cells[name].version != cell.version {
			return false
		}
	}
	return true
}

// hasWriters is false for a row with a cell whose agent the copy does not know.
func (r *progressCopyRow) hasWriters() bool {
	for _, cell := range r.cells {
		if cell.origin.site == "" {
			return false
		}
	}
	return true
}

func (c *comparison) wholeRow(table, key string, wanted *progressCopyRow) *progressCopyRow {
	for _, copied := range c.copies {
		if row := copied.tables[table][key]; hasAllOf(row, wanted) {
			return row
		}
	}
	return nil
}

// lackedCells are the inserts of the cells of one row that a copy lacks. The
// second answer is false when the copy has not reached the version of a cell. The
// agents send it then. And the insert would raise the newest version of the copy,
// so that its agent would never ask for the versions before that one. Each insert
// checks this once more, because the copy can be on a new disk when a person sends
// the list.
func lackedCells(shape progressShape, key string, source, held *progressCopyRow, reached map[string]int64) ([]lackedCell, bool) {
	var lacked []lackedCell
	for name, cell := range source.cells {
		if held != nil && held.length == source.length && held.cells[name].version == cell.version {
			continue
		}
		if cell.origin.dbVersion > reached[cell.origin.site] {
			return nil, false
		}
		value := cell.value
		switch name {
		case rowItself:
			value = "NULL"
		case droppedProgressColumn:
			// No comparison reads it, and a copy with a value there has a fault.
			value = "''"
		}
		lacked = append(lacked, lackedCell{origin: cell.origin, sql: fmt.Sprintf(
			`INSERT INTO crsql_changes ("table", pk, cid, val, col_version, db_version, site_id, cl, seq, ts)`+
				` SELECT '%s', crsql_pack_columns(%s), '%s', %s, %d, %d, x'%s', %d, %d, '%s'`+
				` WHERE %[6]d <= (SELECT db_version FROM crsql_db_versions WHERE site_id = x'%[7]s')`,
			shape.table, strings.ReplaceAll(key, "\x1f", ", "), name, value, cell.version, cell.origin.dbVersion,
			cell.origin.site, source.length, cell.origin.seq, cell.origin.stamp)})
	}
	return lacked, true
}

// rowItself is the column under which Corrosion counts the inserts and deletes
// of a row.
const rowItself = "-1"
