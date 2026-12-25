package store

import (
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// refusals lists what two separated copies cannot keep true, or what
// replication cannot carry. Each one says what to write instead.
func refusals(c *sqlite3.Conn, s *Schema) ([]string, error) {
	var found []string
	for i := range s.Tables {
		problems, err := tableRefusals(c, &s.Tables[i])
		if err != nil {
			return nil, err
		}
		found = append(found, problems...)
	}
	for _, index := range s.Indexes {
		if prefix := reservedPrefix(index.Name); prefix != "" {
			found = append(found, fmt.Sprintf("the name of index %q starts with %s, which is reserved: rename it", index.Name, prefix))
		}
	}
	return found, nil
}

func tableRefusals(c *sqlite3.Conn, t *Table) (found []string, err error) {
	say := func(format string, args ...any) {
		found = append(found, fmt.Sprintf("table %q", t.Name)+fmt.Sprintf(format, args...))
	}
	if prefix := reservedPrefix(t.Name); prefix != "" {
		say(" has a name that starts with %s, which is reserved: rename it", prefix)
	}
	for _, name := range t.order {
		if prefix := reservedPrefix(name); prefix != "" {
			say(", column %q has a name that starts with %s, which is reserved: rename it", name, prefix)
		}
	}
	if err := generatedRefusals(c, t, say); err != nil {
		return nil, err
	}
	if len(t.Key) == 0 {
		say(` has no primary key, so the copies cannot tell which rows are the same: add a column such as "id" TEXT NOT NULL PRIMARY KEY`)
	}
	keyCollations, err := indexRefusals(c, t, say)
	if err != nil {
		return nil, err
	}
	if len(t.Key) == 1 && !t.WithoutRowID && keyCollations == nil {
		say(`, column %q is an INTEGER PRIMARY KEY, which SQLite fills with the next free number, so two separated nodes give it to different rows: use a random key and add WITHOUT ROWID after the table's closing parenthesis`, t.Key[0].Name)
	} else {
		keyRefusals(t, keyCollations, say)
	}
	return found, each(c, func(row *sqlite3.Stmt) error {
		say(", column %q references table %q, and the row that it needs can arrive later or be deleted on another node: remove REFERENCES or FOREIGN KEY, and accept a missing row in the program", row.ColumnText(0), row.ColumnText(1))
		return nil
	}, `SELECT "from", "table" FROM pragma_foreign_key_list(?) ORDER BY id, seq`, t.Name)
}

type sayFunc func(format string, args ...any)

func keyRefusals(t *Table, collations map[string]string, say sayFunc) {
	for _, k := range t.Key {
		if !k.NotNull {
			say(", key column %q can be null: write %s NOT NULL", k.Name, strings.TrimSpace(quote(k.Name)+" "+k.Type))
		}
		collation := k.Collation
		if strings.EqualFold(collation, "BINARY") {
			collation = collations[k.Name]
		}
		if !strings.EqualFold(collation, "BINARY") {
			say(", key column %q has the collation %s, so rows with different keys are the same row: remove COLLATE", k.Name, collation)
		}
	}
}

func generatedRefusals(c *sqlite3.Conn, t *Table, say sayFunc) error {
	return each(c, func(row *sqlite3.Stmt) error {
		say(", column %q is generated: compute the value in the program or in the query", row.ColumnText(0))
		return nil
	}, `SELECT name FROM pragma_table_xinfo(?) WHERE hidden <> 0 ORDER BY cid`, t.Name)
}

// indexRefusals reports each UNIQUE outside the primary key. It returns the
// collations of the key's index, and nil when the key is the rowid, which
// has no index.
func indexRefusals(c *sqlite3.Conn, t *Table, say sayFunc) (map[string]string, error) {
	type index struct{ name, origin string }
	var unique []index
	err := each(c, func(row *sqlite3.Stmt) error {
		unique = append(unique, index{row.ColumnText(0), row.ColumnText(1)})
		return nil
	}, `SELECT name, origin FROM pragma_index_list(?) WHERE "unique" ORDER BY seq`, t.Name)
	if err != nil {
		return nil, err
	}
	var key map[string]string
	for _, u := range unique {
		collations, names := map[string]string{}, []string{}
		err := each(c, func(row *sqlite3.Stmt) error {
			collations[row.ColumnText(0)] = row.ColumnText(1)
			names = append(names, fmt.Sprintf("%q", row.ColumnText(0)))
			return nil
		}, `SELECT name, coll FROM pragma_index_xinfo(?) WHERE key ORDER BY seqno`, u.name)
		if err != nil {
			return nil, err
		}
		const why = "and two separated nodes can both write the same value: put the value in the primary key, or accept duplicates in the program"
		switch {
		case u.origin == "pk":
			key = collations
		case u.origin == "c":
			say(", index %q is UNIQUE, %s", u.name, why)
		case len(names) == 1:
			say(", column %s is UNIQUE, %s", names[0], why)
		default:
			say(", columns %s are UNIQUE, %s", strings.Join(names, ", "), why)
		}
	}
	return key, nil
}

// reservedPrefix returns the prefix of a name that belongs to SQLite or to
// this component. SQL compares names with no regard to case.
func reservedPrefix(name string) string {
	for _, prefix := range []string{"liken_", "sqlite_"} {
		if len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			return prefix
		}
	}
	return ""
}
