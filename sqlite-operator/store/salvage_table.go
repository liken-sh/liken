package store

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// salvageWay lists the rows of a table along one index.
type salvageWay struct {
	name string
	// list selects a number, the row ID that read needs, and the key when
	// hasKey is true, in the order ASC or DESC.
	list func(order string) string
	// numbered is whether the index is in the order of the number. The
	// parameter of list is then the first number to read, so a scan can go
	// on after a damaged page.
	numbered    bool
	newestFirst bool
	hasKey      bool
	// read gives a row and its version. Its parameter is the row ID when
	// byRowID is true or list gives no key, and otherwise the key.
	read    string
	byRowID bool
	// visit gets each entry of list instead of read.
	visit func(*sqlite3.Stmt) error
}

// salvageTable reads a table without the parts that a normal read trusts,
// such as liken_sites, which can be on a damaged page.
type salvageTable struct {
	*table
	bySeq  salvageWay
	others []salvageWay
	// ofRows and ofVersions read the leaves of the table and of its versions, and
	// find the other half by the key.
	ofRows, ofVersions *salvageWay
	// listRows and listVersions give the place of each row and its key.
	// readVersion and readPair read from those places without an index.
	listRows, listVersions *salvageWay
	readVersion, readPair  string
	// readStray reads the contents of a row alone.
	readStray string
	// witnesses look for a deleted row's key on another page. The first
	// parameter is the counter, the second is the leaf, and then the key.
	witnesses []string
}

func newSalvageTable(t *table) *salvageTable {
	s := &salvageTable{table: t}
	name, shadow := quote(t.Name), quote(shadowName(t.Name))
	key := keyList(t.Table, "")
	seqIndex, leafIndex := " INDEXED BY "+quote("liken_seq_"+t.Name), " INDEXED BY "+quote("liken_leaf_"+t.Name)
	var keyNames, sorted []string
	for _, k := range t.Key {
		keyNames = append(keyNames, k.Name)
		sorted = append(sorted, quote(k.Name))
	}
	// Two columns follow those of change: what the trigger wrote.
	selection := "SELECT " + t.selection("0") + ", s.liken_dead, s.liken_past FROM "
	join := " LEFT JOIN " + name + " AS t ON " + keyEquals(t.Table, "t.", "s.") + " WHERE "
	byKey := selection + shadow + " AS s" + join + keyIs(t.Table, "s.", 1)

	inOrder := func(columns, from string) func(string) string {
		return func(order string) string {
			return "SELECT " + columns + " FROM " + from + " ORDER BY " + strings.Join(sorted, " "+order+", ") + " " + order
		}
	}
	numbered := func(column, columns, from string) func(string) string {
		return func(order string) string {
			after := map[string]string{"ASC": " >= ", "DESC": " <= "}[order]
			return "SELECT " + column + ", " + columns + " FROM " + from + " WHERE " + column + after + "? ORDER BY " + column + " " + order
		}
	}

	inIndex := func(index, is string) string {
		return "SELECT 1 FROM " + shadow + " AS s" + index + " WHERE " + is + " AND " + keyIs(t.Table, "s.", 3)
	}
	s.bySeq = salvageWay{name: "by the counter", numbered: true, newestFirst: true, hasKey: true, read: byKey, list: numbered("liken_seq", "0, "+key, shadow+seqIndex)}
	byLeaf := salvageWay{name: "by the leaf", numbered: true, hasKey: true, read: byKey, list: numbered("liken_leaf", "0, "+key, shadow+leafIndex)}
	keyOrder := " NOT INDEXED"
	byKeyOfVersions := salvageWay{name: "by the key of its versions", hasKey: true, read: byKey, list: inOrder("0, 0, "+key, shadow+keyOrder)}
	if shadowHasRowID(t.Table) {
		// Only the index of the key has the key a second time. SQLite reads
		// it from there and not from the row, so a witness compares the two.
		keyOrder = " INDEXED BY " + quote("sqlite_autoindex_"+shadowName(t.Name)+"_1")
		byKeyOfVersions.list = inOrder("0, 0, "+key, shadow+keyOrder)
		s.witnesses = []string{"SELECT 1 WHERE EXISTS (" + inIndex(keyOrder, "liken_seq = ?1 AND ?2 = ?2") + ") AND EXISTS (" + inIndex(seqIndex, "liken_seq = ?1") + ")"}
		// The other two have the row ID, so a scan of them does not stop at
		// a damaged page of the versions. A key with all three names of the
		// row ID hides it, and then they give the key, from those pages.
		if id := rowIDName(keyNames); id != "" {
			s.witnesses = []string{"SELECT 1 FROM " + shadow + " AS i" + keyOrder + " CROSS JOIN " + shadow + " AS s NOT INDEXED ON s." + id + " = i." + id +
				" WHERE " + keyIs(t.Table, "i.", 3) + " AND " + keyEquals(t.Table, "s.", "i.") + " AND s.liken_seq = ?1 AND ?2 = ?2"}
			byID := selection + shadow + " AS s NOT INDEXED" + join + "s." + id + " = ?"
			// The key in the index can be wrong, so the key of the row counts.
			byKeyOfVersions.byRowID, byKeyOfVersions.read, byKeyOfVersions.list = true, byID, inOrder("0, "+id+", "+key, shadow+keyOrder)
			s.bySeq.hasKey, s.bySeq.read, s.bySeq.list = false, byID, numbered("liken_seq", id, shadow+seqIndex)
			byLeaf.hasKey, byLeaf.read, byLeaf.list = false, byID, numbered("liken_leaf", id, shadow+leafIndex)
			s.others = append(s.others, salvageWay{name: "by the row ID of its versions", numbered: true, read: byID, list: numbered(id, id, shadow+" NOT INDEXED")})
			s.ofVersions = &s.others[0]
		}
	} else {
		s.witnesses = []string{inIndex(seqIndex, "liken_seq = ?1 AND ?2 = ?2"), inIndex(leafIndex, "liken_leaf = ?2 AND ?1 = ?1")}
		// The key is one integer, so these versions have a number too. A key
		// that is text or a blob is past every number, and only the way by the
		// key below finds it from the end.
		s.others = append(s.others, salvageWay{name: "by the number of the key of its versions", numbered: true, hasKey: true, read: byKey, list: numbered(sorted[0], "0, "+key, shadow+keyOrder)})
	}
	if s.others = append(s.others, byKeyOfVersions, byLeaf); !shadowHasRowID(t.Table) {
		s.ofVersions = &byKeyOfVersions
	}
	// No row has it, and SQLite sees that without a scan.
	noRow := "t." + sorted[0] + " = NULL"
	versionAt, rowAt, rowAlone, first := keyIs(t.Table, "s.", 1), "", keyIs(t.Table, "t.", 1), len(t.Key)+1
	if shadowHasRowID(t.Table) {
		versionAt, first = "", 2
		if id := rowIDName(keyNames); id != "" {
			versionAt = "s." + id + " = ?1"
			s.listVersions = &salvageWay{name: "by the row ID of its versions", numbered: true, list: numbered(id, id+", "+key, shadow+" NOT INDEXED")}
		}
	} else {
		s.listVersions = &salvageWay{name: byKeyOfVersions.name, list: inOrder("0, 0, "+key, shadow+keyOrder)}
	}
	if t.WithoutRowID {
		rowAt = keyIs(t.Table, "t.", first)
		s.others = append(s.others, salvageWay{name: "by its key", hasKey: true, read: byKey, list: inOrder("0, 0, "+key, name+" NOT INDEXED")})
		s.listRows = &salvageWay{name: "by its key", list: s.others[len(s.others)-1].list}
	} else if id := rowIDName(t.order); id != "" {
		rowAt, rowAlone, noRow = fmt.Sprint("t.", id, " = ?", first), "t."+id+" = ?1", "t."+id+" = NULL"
		s.others = append(s.others, salvageWay{name: "by its row ID", numbered: true, hasKey: true, byRowID: true,
			read: selection + name + " AS t NOT INDEXED CROSS JOIN " + shadow + " AS s ON " + keyEquals(t.Table, "s.", "t.") + " WHERE t." + id + " = ?",
			list: numbered(id, id+", "+key, name+" NOT INDEXED")})
		s.listRows = &salvageWay{name: "by its row ID", numbered: true, list: s.others[len(s.others)-1].list}
	} else {
		// No order has a name here, and a row with no version has to count too.
		s.others = append(s.others, salvageWay{name: "by its rows", hasKey: true, read: byKey,
			list: func(string) string { return "SELECT 0, 0, " + key + " FROM " + name + " NOT INDEXED" }})
		return s
	}
	s.ofRows = &s.others[len(s.others)-1]
	var columns []string
	for _, c := range t.Columns {
		columns = append(columns, "t."+quote(c.Name))
	}
	s.readStray = "SELECT " + strings.Join(append(columns, "0"), ", ") + " FROM " + name + " AS t NOT INDEXED WHERE " + rowAlone
	s.readVersion = selection + shadow + " AS s NOT INDEXED LEFT JOIN " + name + " AS t NOT INDEXED ON " + noRow + " WHERE " + versionAt
	s.readPair = selection + shadow + " AS s NOT INDEXED CROSS JOIN " + name + " AS t NOT INDEXED ON " + rowAt + " AND " + keyEquals(t.Table, "t.", "s.") + " WHERE " + versionAt
	return s
}

// keyIs compares the key with parameters, from the one with this number.
func keyIs(t *Table, prefix string, first int) string {
	parts := make([]string, len(t.Key))
	for i, k := range t.Key {
		parts[i] = fmt.Sprint(prefix, quote(k.Name), " = ?", first+i)
	}
	return strings.Join(parts, " AND ")
}

// rowIDName is the name of the row ID that no column hides, or empty.
func rowIDName(columns []string) string {
	for _, name := range []string{"rowid", "_rowid_", "oid"} {
		if !slices.ContainsFunc(columns, func(column string) bool { return strings.EqualFold(column, name) }) {
			return name
		}
	}
	return ""
}
