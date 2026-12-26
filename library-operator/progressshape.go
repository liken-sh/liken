package main

// progressshape.go is what a comparison of two copies of the progress store
// must know of the tables: the columns, which of them are the key, and the
// default of each. The images are built without the schema file, so this list
// repeats it, and a test holds the two together.

import (
	"fmt"
	"slices"
	"strings"
)

// droppedProgressColumn is the column of plays that a Database does not have.
// No program writes it, and a comparison reports a row that has it all the
// same (progresscopies.go).
const droppedProgressColumn = "watch"

type progressColumn struct {
	name string
	key  bool
	// The default as SQL, which is also what quote() makes of its value.
	fallback string
}

type progressShape struct {
	table   string
	columns []progressColumn
}

// progressShapes are the tables in the order of progressTables, each with its
// columns in the order of the schema file.
var progressShapes = []progressShape{
	shapeOf("plays", "play", "player", "library", "watch", "started#", "ended#", "item#", "position#", "duration#",
		"phase", "season#", "episode#", "recorded#", "position_version", "play_uid", "attempt#", "pod_uid"),
	shapeOf("play_people", "play", "person"),
	shapeOf("play_aliases", "play", "provider", "id"),
	shapeOf("recommendations", "recommendation", "kind", "player", "at#"),
	shapeOf("recommendation_people", "recommendation", "recommender", "recipient", "withdrawn#"),
	shapeOf("recommendation_aliases", "recommendation", "provider", "id"),
}

// shapeOf takes the names of the columns, with a # after each number.
func shapeOf(table string, columns ...string) progressShape {
	shape := progressShape{table: table}
	for _, name := range columns {
		name, number := strings.CutSuffix(name, "#")
		column := progressColumn{name: name, key: slices.Contains(progressKeys[table], name), fallback: "''"}
		if number {
			column.fallback = "0"
		}
		shape.columns = append(shape.columns, column)
	}
	return shape
}

// compared are the columns whose values two copies must have in common.
func (s progressShape) compared() []progressColumn {
	var columns []progressColumn
	for _, column := range s.columns {
		if column.name != droppedProgressColumn {
			columns = append(columns, column)
		}
	}
	return columns
}

// keyText is SQL for the key of a row of the table or the alias from, as one
// text. quote() tells 1 from '1', so two keys have one text only when they are
// equal.
func (s progressShape) keyText(from string) string {
	var parts []string
	for _, column := range s.columns {
		if column.key {
			parts = append(parts, fmt.Sprintf(`quote(%s."%s")`, from, column.name))
		}
	}
	return strings.Join(parts, " || char(31) || ")
}

// put is SQL that writes one row whole. The text of the row has its compared
// columns through quote(), as a comparison reads them (progressCopyRow).
func (s progressShape) put(text string) string {
	var names, keys, sets []string
	for _, column := range s.compared() {
		names = append(names, column.name)
		if column.key {
			keys = append(keys, column.name)
			continue
		}
		sets = append(sets, column.name+" = excluded."+column.name)
	}
	conflict := `DO NOTHING`
	if len(sets) > 0 {
		conflict = `DO UPDATE SET ` + strings.Join(sets, ", ")
	}
	return `INSERT INTO ` + s.table + ` (` + strings.Join(names, ", ") + `) VALUES (` +
		strings.ReplaceAll(text, "\x1f", ", ") + `) ON CONFLICT (` + strings.Join(keys, ", ") + `) ` + conflict
}
