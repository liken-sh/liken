package store

import (
	"fmt"
	"strings"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// stateTables hold what a copy knows about itself. liken_state is public:
// a program reads site and seq there. liken_copy is the agent's: format is
// the version of these tables, boot and inode tell a file that went back in
// time, and schema is the text that the tables came from. liken_sites has
// every site that this copy ever had. liken_lost is public except for sum,
// the identity of a record, and row, its encoding.
const stateTables = `
CREATE TABLE liken_state(
  id INTEGER PRIMARY KEY CHECK (id = 1),
  site INTEGER NOT NULL,
  seq INTEGER NOT NULL,
  sealed_through INTEGER NOT NULL,
  held_through INTEGER NOT NULL,
  stamps INTEGER NOT NULL,
  sealed_edits INTEGER NOT NULL,
  whole INTEGER NOT NULL);
CREATE TABLE liken_copy(
  id INTEGER PRIMARY KEY CHECK (id = 1),
  format INTEGER NOT NULL,
  boot TEXT NOT NULL,
  inode INTEGER NOT NULL,
  schema TEXT NOT NULL);
CREATE TABLE liken_sites(site INTEGER PRIMARY KEY);
CREATE TABLE liken_lost(
  day INTEGER NOT NULL,
  reason TEXT NOT NULL,
  table_name TEXT NOT NULL,
  key TEXT NOT NULL,
  dead INTEGER NOT NULL,
  contents TEXT NOT NULL,
  at INTEGER NOT NULL,
  site INTEGER NOT NULL,
  n INTEGER NOT NULL,
  sum BLOB PRIMARY KEY NOT NULL,
  row BLOB NOT NULL) WITHOUT ROWID;
CREATE INDEX liken_lost_day ON liken_lost(day);`

// The shadow tables and the table's own names share one namespace, so each
// kind of name has its own prefix. The schema refuses names with liken_.
func shadowName(table string) string { return "liken_sync_" + table }

// versionColumns is how many columns the table has after those of the key.
const versionColumns = 11

// shadowTable is the table with the version of each row.
// A key column has the affinity of the original, so a join of the two uses
// the primary key.
func shadowTable(t *Table) string {
	var columns []string
	for _, k := range t.Key {
		columns = append(columns, quote(k.Name)+" "+k.affinity+" NOT NULL")
	}
	suffix := ""
	if !shadowHasRowID(t) {
		suffix = " WITHOUT ROWID"
	}
	name := quote(shadowName(t.Name))
	return "CREATE TABLE " + name + "(" + strings.Join(columns, ", ") + `,
  liken_seq INTEGER NOT NULL,
  liken_edits INTEGER NOT NULL,
  liken_at INTEGER NOT NULL,
  liken_site INTEGER NOT NULL,
  liken_n INTEGER NOT NULL,
  liken_lo INTEGER NOT NULL,
  liken_past TEXT NOT NULL,
  liken_dead INTEGER NOT NULL,
  liken_sum BLOB,
  liken_sealed INTEGER NOT NULL,
  liken_leaf INTEGER,
  PRIMARY KEY (` + keyList(t, "") + `))` + suffix
}

type shadowIndex struct{ name, sql string }

func shadowIndexes(t *Table) []shadowIndex {
	make := func(kind, columns string) shadowIndex {
		name := kind + t.Name
		return shadowIndex{name, "CREATE INDEX " + quote(name) + " ON " + quote(shadowName(t.Name)) + "(" + columns}
	}
	return []shadowIndex{
		make("liken_seq_", "liken_seq, liken_edits)"),
		// Keep the old leaf through subsequent edits. It still holds the
		// previous checksum until the next seal.
		// The checksum is in it for LeafSums, which then reads no row of the table.
		make("liken_leaf_", "liken_leaf, liken_sum) WHERE liken_leaf IS NOT NULL"),
		// It is empty in almost every copy, so a count of these rows is quick.
		make("liken_doubtful_", "liken_at) WHERE liken_at < 0"),
	}
}

// shadowHasRowID reports which of the two layouts a shadow table has. A
// stable rowid keeps the secondary indexes small and puts new rows in the
// order in which the agent first seals them. A single INTEGER primary key
// would alias that rowid, rejecting text and blobs the original table can
// store.
func shadowHasRowID(t *Table) bool { return len(t.Key) != 1 || t.Key[0].affinity != "INTEGER" }

// affinity follows the rules of https://sqlite.org/datatype3.html, section
// 3.1, in their order.
func affinity(declared string, strict bool) string {
	declared = strings.ToUpper(declared)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(declared, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("INT"):
		return "INTEGER"
	case has("CHAR", "CLOB", "TEXT"):
		return "TEXT"
	case declared == "", has("BLOB"), strict && declared == "ANY":
		return "BLOB"
	case has("REAL", "FLOA", "DOUB"):
		return "REAL"
	}
	return "NUMERIC"
}

// keyList is the key's columns, each with a prefix such as "new.".
func keyList(t *Table, prefix string) string {
	names := make([]string, len(t.Key))
	for i, k := range t.Key {
		names[i] = prefix + quote(k.Name)
	}
	return strings.Join(names, ", ")
}

// keyEquals compares each key column of two sides.
func keyEquals(t *Table, a, b string) string {
	parts := make([]string, len(t.Key))
	for i, k := range t.Key {
		parts[i] = a + quote(k.Name) + " = " + b + quote(k.Name)
	}
	return strings.Join(parts, " AND ")
}

// MaxRowBytes is the most text and blobs that a row can have, its key
// included. No message between two nodes carries a larger row, so a trigger
// refuses it in the program's own statement.
const MaxRowBytes = 1 << 20

// refuseLarge ends the statement when the new row is too large. It is in a
// trigger that runs after the change, where the values have the type of
// their column: a number in a column of text counts as text.
func refuseLarge(t *Table) string {
	var sizes []string
	for _, name := range t.order {
		value := "new." + quote(name)
		// octet_length is new in SQLite 3.43.
		sizes = append(sizes, "CASE WHEN typeof("+value+") IN ('text', 'blob') THEN length(CAST("+value+" AS BLOB)) ELSE 0 END")
	}
	message := fmt.Sprintf("a row of table %s can have at most %d bytes of text and blobs, its key included: store the large value in a file or an object store, and its address in the row", quote(t.Name), MaxRowBytes)
	return fmt.Sprintf("  SELECT RAISE(ABORT, '%s') WHERE %s > %d;\n", strings.ReplaceAll(message, "'", "''"), sum(sizes), MaxRowBytes)
}

// sum adds the terms in pairs. A chain of 1,000 additions is as deep as
// SQLite allows an expression to be.
func sum(terms []string) string {
	if len(terms) == 1 {
		return terms[0]
	}
	half := len(terms) / 2
	return "(" + sum(terms[:half]) + " + " + sum(terms[half:]) + ")"
}

type trigger struct{ name, sql string }

// triggers are the statements that stamp a changed row in the program's own
// transaction. Every SQLite since 3.24 of 2018 can run them.
func triggers(t *Table) []trigger {
	make := func(kind, event, when string, stamps ...string) trigger {
		name := "liken_" + kind + "_" + t.Name
		return trigger{name, "CREATE TRIGGER " + quote(name) + " AFTER " + event + " ON " + quote(t.Name) + when +
			" BEGIN\n" + strings.Join(stamps, "") + "END"}
	}
	moved := `(` + keyList(t, "old.") + `) IS NOT (` + keyList(t, "new.") + `)`
	// Only a statement that names a column of the key compiles this trigger, and
	// compiling it takes as long as compiling all others. In a table with an
	// INTEGER PRIMARY KEY, the rowid would be one more name of the key. The schema
	// refuses those.
	moves := "UPDATE OF " + keyList(t, "")
	all := []trigger{
		make("insert", "INSERT", "", refuseLarge(t), stamp(t, "new.")),
		make("delete", "DELETE", "", stamp(t, "old.")),
		make("move", moves, " WHEN "+moved, refuseLarge(t), stamp(t, "old."), stamp(t, "new.")),
	}
	return append(all, make("update", "UPDATE", " WHEN NOT ("+moved+") AND ("+changed(t)+")", refuseLarge(t), stamp(t, "new.")))
}

// changed compares the stored values: a collation can call two texts equal,
// and 1 equals 1.0. A program that writes the same contents to a doubtful row
// confirms them, so that is an edit too. SQLite looks for the version only when
// nothing else changed. But a trigger that reads the shadow table and writes it
// needs a temporary table, which costs about 4 µs for each row. A trigger of its
// own would double the time to prepare an UPDATE. One row value for all columns keeps the expression flat,
// because SQLite limits the depth of one to 1,000.
func changed(t *Table) string {
	doubtful := "EXISTS (SELECT 1 FROM " + quote(shadowName(t.Name)) + " AS s WHERE " + keyEquals(t, "s.", "new.") + " AND s.liken_at < 0)"
	if len(t.Columns) == 0 {
		return doubtful
	}
	side := func(prefix, format string) string {
		parts := make([]string, len(t.Columns))
		for i, c := range t.Columns {
			parts[i] = fmt.Sprintf(format, prefix+quote(c.Name))
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	return side("old.", "%s COLLATE BINARY") + " IS NOT " + side("new.", "%s COLLATE BINARY") +
		" OR " + side("old.", "typeof(%s)") + " IS NOT " + side("new.", "typeof(%s)") + " OR " + doubtful
}

// countEdit is the number of edits of a row since the counter passed
// sealed_through. checkCounter needs it. It is in the index of the counter, so a
// row that the index hides is missing from the sum. liken_state has stamps and
// sealed_edits for the same check: stamps rises with seq, and sealed_edits is how
// many of the edits are not in that sum.
const countEdit = `CASE WHEN liken_seq > (SELECT sealed_through FROM liken_state) THEN liken_edits + 1 ELSE 1 END`

// clock is the milliseconds since the Unix epoch. unixepoch('subsec') gives
// null in a SQLite before 3.42. A clock before 1970 gives 1, because a time below
// 0 marks a version that the replication logic doubts.
const clock = `max(1, CAST(round((julianday('now') - 2440587.5) * 86400000.0) AS INTEGER))`

// stamp writes the version that replica.Next returns for the row of one
// side of the trigger. Whether the row is deleted comes from the table and
// not from the kind of the trigger: a program's TEMP trigger runs first,
// and can delete the row that was just inserted. The old checksum stays,
// because the tree of fingerprints contains it until the row is sealed.
//
// The statements read liken_state without its id. A flipped bit in the id would
// otherwise turn every edit into one with no version. With no row at all, the
// write fails. In a trigger, changes() is about its own last statement.
func stamp(t *Table, side string) string {
	return fmt.Sprintf(`  UPDATE liken_state SET seq = seq + 1, stamps = stamps + 1;
  SELECT RAISE(ABORT, 'the row of liken_state is missing, so this write has no version: the agent of sqlite-operator repairs the copy within seconds, so try the write again') WHERE changes() = 0;
  INSERT INTO %[1]s(%[2]s, liken_seq, liken_at, liken_site, liken_n, liken_lo, liken_past, liken_dead, liken_sealed, liken_edits)
  SELECT %[3]s, s.seq, %[4]s, s.site, s.seq, s.seq, '',
    NOT EXISTS (SELECT 1 FROM %[5]s AS x WHERE %[6]s), 0, 1
  FROM liken_state AS s WHERE true
  ON CONFLICT(%[2]s) DO UPDATE SET
    liken_seq = excluded.liken_seq,
    liken_at = max(excluded.liken_at, liken_at + 1),
    liken_site = excluded.liken_site,
    liken_n = excluded.liken_n,
    liken_lo = CASE WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_lo ELSE excluded.liken_lo END,
    liken_past = CASE
      WHEN liken_site = excluded.liken_site AND liken_n < excluded.liken_n THEN liken_past
      WHEN length(liken_past) - length(replace(liken_past, ';', '')) < %[7]d
        THEN liken_past || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
      ELSE substr(liken_past, instr(liken_past, ';') + 1) || liken_site || ' ' || liken_lo || ' ' || liken_n || ';'
    END,
    liken_dead = excluded.liken_dead,
    liken_sealed = 0,
    liken_edits = `+countEdit+`;
`, quote(shadowName(t.Name)), keyList(t, ""), keyList(t, side), clock, quote(t.Name), keyEquals(t, "x.", side), replica.MaxPast)
}
