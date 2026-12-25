package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// Compare returns the statements that change a database from the old schema
// to the new one, or an error that says why the change cannot be made while
// some copies still have the old one. A nil old is an empty database.
func Compare(ctx context.Context, old, new *Schema) ([]string, error) {
	if old == nil {
		old = &Schema{}
	}
	var drops, alters, creates, indexes, problems []string
	for i := range old.Tables {
		was := &old.Tables[i]
		is := new.table(was.Name)
		if is == nil {
			problems = append(problems, fmt.Sprintf("table %q is missing: a schema can only add tables, so put it back", was.Name))
			continue
		}
		added, wrong := compareTable(was, is)
		alters = append(alters, added...)
		problems = append(problems, wrong...)
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("the schema can only add tables, columns, and indexes, and remove indexes: %s", strings.Join(problems, "; "))
	}
	for _, is := range new.Tables {
		if old.table(is.Name) == nil {
			creates = append(creates, is.sql)
		}
	}
	same := func(a, b Index) bool {
		return a.Name == b.Name && slices.Equal(normalAll(tokens(a.sql)), normalAll(tokens(b.sql)))
	}
	for _, was := range old.Indexes {
		if !slices.ContainsFunc(new.Indexes, func(is Index) bool { return same(was, is) }) {
			drops = append(drops, "DROP INDEX "+quote(was.Name))
		}
	}
	for _, is := range new.Indexes {
		if !slices.ContainsFunc(old.Indexes, func(was Index) bool { return same(was, is) }) {
			indexes = append(indexes, is.sql)
		}
	}
	statements := slices.Concat(drops, alters, creates, indexes)
	return statements, rehearse(ctx, old, new, statements)
}

// compareTable returns the statements that add the new columns, and what
// else changed.
func compareTable(was, is *Table) (alters, problems []string) {
	say := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf("table %q: ", was.Name)+fmt.Sprintf(format, args...))
	}
	if a, b := keyText(is), keyText(was); a != b {
		say("the primary key is %s and was %s", a, b)
	}
	if was.WithoutRowID != is.WithoutRowID {
		say("WITHOUT ROWID was added or removed")
	}
	if was.Strict != is.Strict {
		say("STRICT was added or removed")
	}
	for _, name := range was.order {
		if column := is.column(name); column == nil {
			say("column %q is missing", name)
		} else {
			compareColumn(was.column(name), column, say)
		}
	}
	var added []string
	for i, name := range is.order {
		if was.column(name) != nil {
			continue
		}
		if len(problems) == 0 && i < len(was.order) {
			say("new column %q is before column %q: write it after the last column, because a copy that has the table adds it there", name, is.order[i+1])
		}
		added = append(added, name)
		newColumn(is.column(name), say)
	}
	if len(problems) > 0 {
		return nil, problems
	}
	before, after := define(was.sql), define(is.sql)
	if !slices.EqualFunc(before.items, after.without(added), func(a, b item) bool { return slices.Equal(a.tokens, b.tokens) }) ||
		!slices.Equal(before.options, after.options) {
		say("the definition of a column or a constraint changed, such as a CHECK")
		return nil, problems
	}
	for _, name := range added {
		alters = append(alters, "ALTER TABLE "+quote(was.Name)+" ADD COLUMN "+after.column(name).text)
	}
	return alters, nil
}

func (t *Table) column(name string) *Column {
	for _, columns := range [][]Column{t.Key, t.Columns} {
		for i := range columns {
			if columns[i].Name == name {
				return &columns[i]
			}
		}
	}
	return nil
}

func keyText(t *Table) string {
	names := make([]string, len(t.Key))
	for i, k := range t.Key {
		names[i] = quote(k.Name)
	}
	return "(" + strings.Join(names, ", ") + ")"
}

func compareColumn(was, is *Column, say sayFunc) {
	if !strings.EqualFold(was.Type, is.Type) {
		say("column %q has the type %q and had %q", is.Name, is.Type, was.Type)
	}
	if !strings.EqualFold(was.Collation, is.Collation) {
		say("column %q has the collation %q and had %q", is.Name, is.Collation, was.Collation)
	}
	switch {
	case is.NotNull && !was.NotNull:
		say("column %q is NOT NULL now, and a copy can have a null there", is.Name)
	case was.NotNull && !is.NotNull:
		say("column %q was NOT NULL, and a copy with the old schema refuses a null", is.Name)
	}
	switch {
	case was.hasDefault && !is.hasDefault:
		say("column %q has no default and had %q", is.Name, was.defaultSQL)
	case is.hasDefault && !was.hasDefault:
		say("column %q has the default %q and had none", is.Name, is.defaultSQL)
	case !slices.Equal(tokens(was.defaultSQL), tokens(is.defaultSQL)):
		say("column %q has the default %q and had %q", is.Name, is.defaultSQL, was.defaultSQL)
	}
}

func newColumn(c *Column, say sayFunc) {
	switch {
	case c.NotNull && !c.hasDefault:
		say("new column %q is NOT NULL and has no default, so the rows that exist have no value for it: add a DEFAULT", c.Name)
	case c.hasDefault && c.Default == nil:
		say("new column %q has the default %q, which is not a constant, so each copy would give the rows that exist another value: write a constant", c.Name, c.defaultSQL)
	case c.NotNull && c.Default.Type == replica.Null:
		say("new column %q is NOT NULL and its default is null: write another default", c.Name)
	}
}

// rehearse runs the statements on the old schema in memory, and checks that
// the result is the new schema. So a fault in the comparison stops here and
// not on the copies.
func rehearse(ctx context.Context, old, new *Schema, statements []string) error {
	c, err := sqlite3.OpenContext(ctx, ":memory:")
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetInterrupt(ctx)
	setup := []string{}
	for _, t := range old.Tables {
		setup = append(setup, t.sql)
	}
	for _, i := range old.Indexes {
		setup = append(setup, i.sql)
	}
	for _, sql := range slices.Concat(setup, statements) {
		if err := c.Exec(sql); err != nil {
			return fmt.Errorf("trying the new schema in memory, statement %q: %w", shorten(sql), err)
		}
	}
	got, err := inspect(c)
	if err != nil {
		return fmt.Errorf("trying the new schema in memory: %w", err)
	}
	return got.matches(new)
}

// matches reports how the tables of a database differ from those of the
// schema that it should have. Tables that the schema does not name are not
// its business: a program can keep its own.
func (s *Schema) matches(want *Schema) error {
	for i := range want.Tables {
		name := want.Tables[i].Name
		got := s.table(name)
		if got == nil {
			return fmt.Errorf("table %q is missing from the database", name)
		}
		alters, problems := compareTable(got, &want.Tables[i])
		if len(problems) > 0 {
			return fmt.Errorf("the database does not match its schema: %s", strings.Join(problems, "; "))
		}
		if len(alters) > 0 {
			return fmt.Errorf("the database does not match its schema: %s has not run", alters[0])
		}
	}
	return nil
}
