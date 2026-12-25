package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// doubtful is what a program learns that waits for all that the copy has.
func (m *machine) doubtful(s notify.State) *notify.DoubtfulError {
	t := m.w.t
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), within)
	defer cancel()
	err := notify.New(filepath.Join(m.copyDir(), notifySocket)).WaitAll(ctx, func(context.Context) (notify.State, error) { return s, nil })
	if err == nil {
		return nil
	}
	named, ok := errors.AsType[*notify.DoubtfulError](err)
	if !ok {
		t.Fatal(err)
	}
	return named
}

func (m *machine) stateNow() (s notify.State) {
	s.Site, s.Seq = m.state().Site, m.state().Seq
	return s
}

// TestAProgramLearnsOfADoubtfulRow has a program that read the damaged contents of a
// row. It asks before the good ones arrive, and after that.
func TestAProgramLearnsOfADoubtfulRow(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	for _, m := range w.nodes {
		m.start().use()
	}
	a, keepers := w.nodes["a"], []string{"b-keeper", "c-keeper"}
	a.notify().durable(a.set("row", 1))
	w.net.split([]string{"a"}, keepers, true)
	a.spoil("row", 666)
	a.hasMetric(doubtfulRows + "1")
	before := a.stateNow()

	w.net.split([]string{"a"}, keepers, false)
	a.sees("row", 1)
	equal(t, a.doubtful(before).Replaced, true)
	equal(t, a.doubtful(a.stateNow()) == nil, true)
}

// TestAProgramGetsTheNameOfADoubtfulRow has no node with good contents.
func TestAProgramGetsTheNameOfADoubtfulRow(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	for _, m := range w.nodes {
		m.start().use()
	}
	a, keepers := w.nodes["a"], []string{"b-keeper", "c-keeper"}
	a.becomesWhole()
	w.net.split([]string{"a"}, keepers, true)
	check(t, a.withoutTriggers("INSERT INTO plays(id, position) VALUES ('unseen', 5)"))
	a.scrubs()
	a.hasMetric(doubtfulRows + "1")
	eventually(t, "the copy is not whole", func() bool { return !a.saved().Whole })
	a.hasCondition(sqlite.Damaged, "True", "RowsDamaged")
	w.net.split([]string{"a"}, keepers, false)

	named := a.doubtful(a.stateNow())
	equal(t, len(named.Rows), 1)
	equal(t, named.Rows[0].Key, []string{"unseen"})
	a.notify().durable(a.set("unseen", 6))
	equal(t, a.doubtful(a.stateNow()) == nil, true)
	a.becomesWhole()
}

// withoutTriggers writes as a program that turns them off.
func (m *machine) withoutTriggers(query string) error {
	c, err := sqlite3.Open(filepath.Join(m.copyDir(), store.FileName))
	if err != nil {
		return err
	}
	_, err = c.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, false)
	return errors.Join(err, c.BusyTimeout(within), c.Exec(query), c.Close())
}
