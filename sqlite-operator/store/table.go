package store

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// ownSite says that this copy made the edit. The site of now counts even when
// its row of liken_sites is damaged: an edit that looks like that of a peer is
// not sent, and a wait for it would end with no other copy.
const ownSite = "(s.liken_site = (SELECT site FROM liken_state) OR s.liken_site IN (SELECT site FROM liken_sites))"

// table is a table with the statements that the agent runs on it.
type table struct {
	*Table
	// sorted has the places of Columns, sorted by name, which is the order
	// of the encoding.
	sorted []int

	readRow, changes, sums, leaf, leafSums string
	// readAgain is readRow, and hasVersion and hasRow look for a key in the versions
	// and in the table, all without the indexes that name a row.
	readAgain, hasVersion, hasRow    string
	delete, write, writeShadow, seal string
	edits, doubtful, doubtfulKeys    string
	// indexed has the places of the Columns that an index of the schema has, and
	// readIndexed reads them. See writeChanged.
	indexed     []int
	readIndexed string
	insert      string // write without what it does to a row that is there
	written     map[string]string
	// firstKeys and nextKeys list the keys of the table, each with whether it
	// has no version. readStray is the contents of one row.
	firstKeys, nextKeys, readStray string
}

func prepareTables(s *Schema) map[string]*table {
	tables := map[string]*table{}
	for i := range s.Tables {
		tables[s.Tables[i].Name] = prepareTable(&s.Tables[i], s.Indexes)
	}
	return tables
}

func prepareTable(t *Table, indexes []Index) *table {
	p := &table{Table: t, written: map[string]string{}}
	for i, c := range t.Columns {
		p.sorted = append(p.sorted, i)
		if slices.ContainsFunc(indexes, func(x Index) bool { return x.Table == t.Name && slices.Contains(x.columns, c.Name) }) {
			p.indexed = append(p.indexed, i)
		}
	}
	slices.SortFunc(p.sorted, func(a, b int) int { return strings.Compare(t.Columns[a].Name, t.Columns[b].Name) })

	name, shadow := quote(t.Name), quote(shadowName(t.Name))
	key := keyList(t, "")
	var all []string
	for _, c := range t.Columns {
		all = append(all, quote(c.Name))
	}
	isKey, plainKey := make([]string, len(t.Key)), make([]string, len(t.Key))
	for i, k := range t.Key {
		plainKey[i] = quote(k.Name) + " = ?"
		isKey[i] = "s." + plainKey[i]
	}
	whereKey := strings.Join(plainKey, " AND ")

	// A name can have a percent sign, so this is no format for Sprintf.
	selection := "SELECT " + p.selection(ownSite) + ", s.liken_dead FROM "
	from := selection + shadow + " AS s "
	join := " LEFT JOIN " + name + " AS t ON " + keyEquals(t, "t.", "s.")
	p.readRow = from + join + " WHERE " + strings.Join(isKey, " AND ")
	p.readAgain = selection + shadow + " AS s NOT INDEXED LEFT JOIN " + name + " AS t NOT INDEXED ON " + keyEquals(t, "t.", "s.") + " WHERE " + strings.Join(isKey, " AND ")
	p.hasVersion = "SELECT 1 FROM " + shadow + " NOT INDEXED WHERE " + whereKey
	p.hasRow = "SELECT 1 FROM " + name + " NOT INDEXED WHERE " + whereKey
	// SQLite takes each column from the index that has it, also when it reads the row. So for
	// the list of a leaf, an index only finds the row, and the second name of the table reads
	// it. In a table without a rowid, SQLite also leaves out a row that only an index has. With
	// a LEFT JOIN such a row is all null, which isGone finds.
	var names []string
	for _, k := range t.Key {
		names = append(names, k.Name)
	}
	sameRow := keyEquals(t, "s.", "i.")
	if id := rowIDName(names); id != "" && shadowHasRowID(t) {
		sameRow = "s." + id + " = i." + id // A column of the key can have the name rowid.
	}
	p.changes = from + "INDEXED BY " + quote("liken_seq_"+t.Name) + join +
		" WHERE s.liken_seq > ? AND s.liken_seq <= ? ORDER BY s.liken_seq LIMIT ?"
	if !shadowHasRowID(t) {
		p.changes = strings.Replace(selection, "s.liken_seq", "i.liken_seq", 1) + shadow + " AS i INDEXED BY " + quote("liken_seq_"+t.Name) +
			" LEFT JOIN " + shadow + " AS s ON " + sameRow + join + " WHERE i.liken_seq > ? AND i.liken_seq <= ? ORDER BY i.liken_seq LIMIT ?"
	}
	p.edits = "SELECT coalesce(sum(liken_edits), 0) FROM " + shadow + " INDEXED BY " + quote("liken_seq_"+t.Name) + " WHERE liken_seq > ? AND liken_seq <= ?"
	isDoubtful := " FROM " + shadow + " INDEXED BY " + quote("liken_doubtful_"+t.Name) + " WHERE liken_at < 0"
	p.doubtful = "SELECT count(*)" + isDoubtful
	p.doubtfulKeys = "SELECT " + key + isDoubtful + " LIMIT ?"
	p.sums = "SELECT liken_leaf, liken_sum FROM " + shadow + " NOT INDEXED WHERE liken_sum IS NOT NULL"
	p.leafSums = "SELECT liken_sum FROM " + shadow + " INDEXED BY " + quote("liken_leaf_"+t.Name) + " WHERE liken_leaf = ? AND liken_sum IS NOT NULL"
	p.leaf = "SELECT s.liken_at, s.liken_site, s.liken_n, s.liken_sum, s.liken_sealed, " + keyList(t, "s.") + " FROM " + shadow +
		" AS i INDEXED BY " + quote("liken_leaf_"+t.Name) + " LEFT JOIN " + shadow + " AS s ON " + sameRow +
		" WHERE i.liken_leaf = ? AND (s.liken_sum IS NOT NULL OR s.liken_at IS NULL)"

	p.delete = "DELETE FROM " + name + " WHERE " + whereKey
	// An upsert keeps the entries of the indexes that do not change.
	p.insert = "INSERT INTO " + name + "(" + strings.Join(append([]string{key}, all...), ", ") + ") VALUES (" +
		places(len(t.Key)+len(t.Columns)) + ") ON CONFLICT(" + key + ") DO "
	p.write = p.insert + p.update(nil)
	if len(p.indexed) > 0 {
		var read []string
		for _, i := range p.indexed {
			read = append(read, quote(t.Columns[i].Name))
		}
		p.readIndexed = "SELECT " + strings.Join(read, ", ") + " FROM " + name + " WHERE " + whereKey
	}
	version := []string{"liken_seq", "liken_at", "liken_site", "liken_n", "liken_lo", "liken_past", "liken_dead", "liken_sum", "liken_leaf", "liken_sealed"}
	var replaced []string
	for _, column := range version {
		replaced = append(replaced, column+" = excluded."+column)
	}
	// REPLACE would give the row another rowid, and write the entries for
	// its key and its leaf again.
	p.writeShadow = "INSERT INTO " + shadow + "(" + key + ", " + strings.Join(version, ", ") + ", liken_edits) VALUES (" +
		places(len(t.Key)+9) + ", 1, 1) ON CONFLICT(" + key + ") DO UPDATE SET " + strings.Join(replaced, ", ") + ", liken_edits = " + countEdit
	p.seal = "UPDATE " + shadow + " SET liken_sum = ?, liken_leaf = ?, liken_sealed = 1 WHERE " + whereKey + " AND liken_seq = ?"

	listed := "SELECT s.liken_seq IS NULL, " + keyList(t, "t.") + " FROM " + name + " AS t LEFT JOIN " + shadow + " AS s ON " + keyEquals(t, "s.", "t.")
	order := " ORDER BY " + keyList(t, "t.") + " LIMIT "
	p.firstKeys = listed + order + "?"
	p.nextKeys = listed + " WHERE (" + keyList(t, "t.") + ") > (" + places(len(t.Key)) + ")" + order + "?"
	p.readStray = "SELECT " + strings.Join(append([]string{"1"}, all...), ", ") + " FROM " + name + " WHERE " + whereKey
	return p
}

// selection has the columns that change reads, of a shadow row s and a row t.
// local is the SQL that says whether this copy wrote the version.
func (t *table) selection(local string) string {
	columns := []string{
		"s.liken_seq", "s.liken_at", "s.liken_site", "s.liken_n", "s.liken_lo", "s.liken_past", "s.liken_sum", "s.liken_sealed",
		local, "s.liken_leaf",
		"t." + quote(t.Key[0].Name) + " IS NULL",
		keyList(t.Table, "s."),
	}
	for _, c := range t.Columns {
		columns = append(columns, "t."+quote(c.Name))
	}
	return strings.Join(columns, ", ")
}

func places(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

// update is what write does to a row that is there, for all columns but some.
func (t *table) update(without []int) string {
	var set []string
	for i, c := range t.Columns {
		if !slices.Contains(without, i) {
			set = append(set, quote(c.Name)+" = excluded."+quote(c.Name))
		}
	}
	if len(set) == 0 {
		return "NOTHING"
	}
	return "UPDATE SET " + strings.Join(set, ", ")
}

// mostWritten bounds how many statements of writeChanged stay prepared.
const mostWritten = 16

// writeChanged is write without the indexed columns that keep their value. SQLite
// writes the entry of an index again when a statement names a column of it, also with
// the same value, and that is one more page of the log for each index.
func (tx *tx) writeChanged(t *table, key []replica.Value, values []*replica.Value) (string, error) {
	if len(t.indexed) == 0 {
		return t.write, nil
	}
	var same []int
	if err := tx.eachValues(func(row *sqlite3.Stmt) error {
		for at, i := range t.indexed {
			if columnValue(row, at).Equal(*values[i]) {
				same = append(same, i)
			}
		}
		return nil
	}, t.readIndexed, key); err != nil || len(same) == 0 {
		return t.write, err
	}
	name := fmt.Sprint(same)
	sql, ok := t.written[name]
	if !ok {
		if len(t.written) == mostWritten {
			return t.write, nil
		}
		sql = t.insert + t.update(same)
		t.written[name] = sql
	}
	return sql, nil
}
