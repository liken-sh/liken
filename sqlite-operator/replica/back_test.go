package replica_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// setBack is a store whose change counter another process sets to 0 after a
// number of reads.
type setBack struct {
	replica.Store
	reads int
}

type setBackTx struct{ replica.Tx }

func (tx setBackTx) State() (replica.State, error) {
	st, err := tx.Tx.State()
	st.Seq = 0
	return st, err
}

func (s *setBack) wrap(f func(replica.Tx) error) func(replica.Tx) error {
	if s.reads > 0 {
		return f
	}
	return func(tx replica.Tx) error { return f(setBackTx{tx}) }
}

func (s *setBack) Update(f func(replica.Tx) error) error { return s.Store.Update(s.wrap(f)) }

func (s *setBack) View(f func(replica.Tx) error) error {
	defer func() { s.reads-- }()
	return s.Store.View(s.wrap(f))
}

// openOn starts the logic of a node again, on another store.
func (l *lab) openOn(name string, store replica.Store) *replica.Copy {
	l.t.Helper()
	l.session++
	c, err := replica.Open(store, l.session<<32, replica.Config{Copies: 2, Durable: true, Registered: true, NewSite: l.newSite})
	l.must(err)
	return c
}

func TestACounterThatGoesBackDuringAnEventStopsTheCopy(t *testing.T) {
	const through = 5
	wake := func(l *lab, c *replica.Copy) error {
		_, err := c.Wake(l.now)
		return err
	}
	wait := func(l *lab, c *replica.Copy) error {
		_, err := c.Wait(l.now, 1, l.state("a").Site, 0, through)
		return err
	}
	for _, tt := range []struct {
		name  string
		reads int // in the event, before the counter goes back
		event func(*lab, *replica.Copy) error
	}{
		{"before a wake", 0, wake},
		{"in a wake", 1, wake},
		{"at the end of a wake", 2, wake},
		{"in a wait", 1, wait},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := newLab(t, "a")
			for i := range int64(through) {
				l.write("a", i, value(i))
			}
			store := &setBack{Store: l.nodes["a"].store, reads: 1000}
			c := l.openOn("a", store)
			l.must(wake(l, c))
			store.reads = tt.reads
			if err := tt.event(l, c); !errors.Is(err, replica.ErrWentBack) {
				t.Errorf("got the error %v, want %v", err, replica.ErrWentBack)
			}
		})
	}
}

// The caller counts the lost records without a list of its own. The clock of b is
// a day behind, so the record of a moves to an earlier day, and is not new again.
func TestACopyCountsItsLostRecords(t *testing.T) {
	l := newLab(t, "a", "b")
	l.cut("b", "a")
	l.write("a", 1, value(1))
	l.now++
	l.write("b", 1, value(2))
	l.connectAll()
	noticed := map[string]int{}
	for len(l.sent) > 0 {
		s := l.sent[0]
		l.sent = l.sent[1:]
		clock := map[string]int64{"a": l.now, "b": l.now - day}
		out, err := l.nodes[s.to].copy.Receive(clock[s.to], s.from, s.Message)
		for reason, n := range out.Lost {
			noticed[fmt.Sprint(s.to, " ", reason)] += n
		}
		l.take(s.to)(out, err)
	}
	for _, name := range l.names {
		var days []int64
		l.must(l.nodes[name].store.View(func(tx replica.Tx) (err error) { days, err = tx.LostDays(); return err }))
		if want := []int64{l.now/day - 1}; !slices.Equal(days, want) {
			t.Errorf("%s has records of the days %v, want %v", name, days, want)
		}
		if got, want := l.nodes[name].copy.LostRecords(), l.lostRecords(name); got != want || want != 1 {
			t.Errorf("%s counts %d lost records, and its store has %d, want 1", name, got, want)
		}
		if got := noticed[name+" "+replica.LostToLaterEdit]; got != 1 {
			t.Errorf("%s reported %d new lost records, want 1", name, got)
		}
	}
}
