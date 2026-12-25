package main

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/reads"
	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// spoil changes a row and no version, as a bad disk does, and lets the scrub find
// it. The row has its checksum before.
func (m *machine) spoil(id string, position int) {
	t := m.w.t
	t.Helper()
	eventually(t, "the row has its checksum", func() bool {
		return m.number("SELECT liken_sealed FROM liken_sync_plays WHERE id = ?", id) == 1
	})
	m.damageRow(id, position)
	m.scrubs()
}

// damageRow is what spoil does before the scrub.
func (m *machine) damageRow(id string, position int) {
	t := m.w.t
	t.Helper()
	c, err := sqlite3.Open(filepath.Join(m.copyDir(), store.FileName))
	check(t, err)
	defer c.Close()
	_, err = c.Config(sqlite3.DBCONFIG_ENABLE_TRIGGER, false)
	check(t, err)
	check(t, c.BusyTimeout(within))
	stmt, _, err := c.Prepare("UPDATE plays SET position = ? WHERE id = ?")
	check(t, err)
	defer stmt.Close()
	check(t, stmt.BindInt(1, position))
	check(t, stmt.BindText(2, id))
	check(t, stmt.Exec())
}

// scrubs lets the copy look at every row again.
func (m *machine) scrubs() {
	m.ask(func(l *live) error { l.scrubAt = time.Now(); return nil })
}

// state is what the core has in the file.
func (m *machine) state() (s replica.State) {
	done := make(chan struct{})
	m.ask(func(l *live) error {
		defer close(done)
		return l.gate.View(func(tx replica.Tx) (err error) { s, err = tx.State(); return err })
	})
	<-done
	return s
}

func (m *machine) hasMetric(line string) {
	m.w.t.Helper()
	eventually(m.w.t, m.name+" has the metric "+line, func() bool { return strings.Contains(m.scrape(), "\n"+line+"\n") })
}

const (
	doubtfulRows = `sqlite_damaged_rows{database="progress",namespace="test"} `
	rowsFound    = `sqlite_damaged_rows_found_total{database="progress",namespace="test"} `
)

// alerts counts what the metric has, of every kind.
func (m *machine) alerts() (n int) {
	for line := range strings.Lines(m.scrape()) {
		if strings.HasPrefix(line, "sqlite_alerts_total{") {
			_, value, _ := strings.Cut(strings.TrimSpace(line), "} ")
			one, err := strconv.Atoi(value)
			check(m.w.t, err)
			n += one
		}
	}
	return n
}

// TestOneDamagedRowIsOneAlert has the ways in which a copy finds the damage, and a
// peer that has the good version. A person counts the alerts.
func TestOneDamagedRowIsOneAlert(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		found func(a, b *machine) // finds the damage on b
		want  int                 // the position after it
	}{
		{"the scrub finds it", func(_, b *machine) { b.damageRow("row", 666); b.scrubs() }, 1},
		{"an edit of a peer finds it", func(a, b *machine) { b.damageRow("row", 666); a.set("row", 2) }, 2},
		{"a start finds it", func(_, b *machine) {
			b.stop()
			b.damageRow("row", 666)
			b.start()
			eventually(b.w.t, "the agent is ready", func() bool { return b.agentReady() == nil })
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, "a-keeper", "b-keeper")
			a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
			a.start().use()
			b.start().use()
			a.becomesWhole()
			b.becomesWhole()
			b.notify().durable(b.set("row", 1))
			eventually(t, "the row has its checksum", func() bool {
				return b.number("SELECT liken_sealed FROM liken_sync_plays WHERE id = 'row'") == 1
			})
			tc.found(a, b)
			b.hasMetric(rowsFound + "1")
			b.sees("row", tc.want)
			b.hasMetric(doubtfulRows + "0")
			b.becomesWhole()
			b.notify().durable(b.set("after", 1)) // Everything of the repair is through.
			equal(t, b.alerts(), 1)
			equal(t, a.alerts(), 0)
			eventually(t, "the Event is there", func() bool { return w.api.posted("DamagedRowsFound") > 0 })
			equal(t, w.api.posted("DamagedRowsFound"), 1)
		})
	}
}

func TestDamagedRows(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper", "d-keeper")
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	w.play([]scenario{
		{"another node has the row", aRowThatAnotherNodeHas},
		{"no other node has the row", aRowThatNobodyElseHas},
		{"a copy with damage does not count", aCopyWithDamage},
		{"a peer says it in a comparison first", aPeerWithDamage},
		{"an answer to a program does not come from before the damage", anAnswerAfterTheDamage},
	})
}

func aRowThatAnotherNodeHas(t *testing.T, w *world) {
	b := w.nodes["b-keeper"]
	b.notify().durable(b.set("elsewhere", 1))
	before := b.state()
	b.spoil("elsewhere", 666)
	b.hasMetric(rowsFound + "1")
	b.sees("elsewhere", 1)
	b.hasMetric(doubtfulRows + "0")
	w.api.hasEvent(t, "DatabaseCopy", "progress-b-keeper", "DamagedRowsFound")
	for _, e := range w.api.events.About("DatabaseCopy", "progress-b-keeper") {
		equal(t, strings.Contains(e.Message, "elsewhere") || strings.Contains(e.Message, "666"), false)
	}
	b.hasCondition(sqlite.Damaged, "False", "NoDamageFound")
	eventually(t, "b counts as whole again", func() bool { return b.saved().Whole && b.state().Whole })
	after := b.state()
	equal(t, after.Site != before.Site, true) // The edit can be one that b made later.
	equal(t, b.saved().Site, after.Site)
	equal(t, w.api.posted("WentBack"), 0)
}

// aRowThatNobodyElseHas ends when a program writes the row.
func aRowThatNobodyElseHas(t *testing.T, w *world) {
	a, b, c := w.nodes["a"], w.nodes["b-keeper"], w.nodes["c-keeper"]
	others := []string{"a", "c-keeper", "d-keeper"}
	w.net.split([]string{"b-keeper"}, others, true)
	b.set("alone", 1)
	b.spoil("alone", 666)
	b.hasCondition(sqlite.Damaged, "True", "RowsDamaged")
	b.hasCondition(sqlite.Damaged, "True", "plays")
	b.stop()
	b.start()
	eventually(t, "the agent is ready", func() bool { return b.agentReady() == nil })
	b.hasMetric(doubtfulRows + "1") // from the file
	b.hasCondition(sqlite.Damaged, "True", "RowsDamaged")
	w.net.split([]string{"b-keeper"}, others, false)
	a.sees("alone", 666)
	c.hasCondition(sqlite.Damaged, "True", "RowsDamaged")
	b.becomesWhole()
	// This is how a person finds them.
	got := string(c.startRead(reads.Request{Query: "SELECT id FROM liken_sync_plays WHERE liken_at < 0"}).rest())
	equal(t, got, `{"columns":["id"]}`+"\n"+`{"row":["alone"]}`+"\n"+`{"end":{"rows":1}}`+"\n")
	a.set("alone", 2)
	for _, m := range w.nodes {
		m.sees("alone", 2)
		m.hasCondition(sqlite.Damaged, "False", "NoDamageFound")
		m.hasMetric(doubtfulRows + "0")
	}
}

// aCopyWithDamage has two of three durable copies in reach, and one of the two
// lost an edit to damage. The third could be the one that confirmed it.
func aCopyWithDamage(t *testing.T, w *world) {
	a, b, d := w.nodes["a"], w.nodes["b-keeper"], w.nodes["d-keeper"]
	d.stop()
	b.set("trust", 1)
	b.spoil("trust", 666)
	eventually(t, "b does not count", func() bool { return !b.saved().Whole && !b.state().Whole })
	b.stop()
	f := b.saved()
	f.Whole = true // as after a crash between the two marks
	check(t, state(b.path("state")).save(f))
	b.start()
	asks := a.notify()
	asks.catchUp()
	asks.staysOpen("b lost something, and d could have it")
	equal(t, b.saved().Whole, false)
	d.start()
	asks.caughtUp()
	b.becomesWhole()
	d.becomesWhole()
}

// aPeerWithDamage has a peer whose greeting did not say yet that it lost something.
func aPeerWithDamage(t *testing.T, w *world) {
	a, c, d := w.nodes["a"], w.nodes["c-keeper"], w.nodes["d-keeper"]
	d.stop()
	eventually(t, "a has no link to d", func() bool {
		linked := make(chan bool)
		a.ask(func(l *live) error { _, up := l.linked[d.name]; linked <- up; return nil })
		return !<-linked
	})
	// With a node away, the answer needs the list of the copies, which a then has.
	asks := a.notify()
	asks.catchUp()
	asks.caughtUp()
	counts := func(whole bool) bool {
		ok := make(chan bool)
		a.ask(func(l *live) error {
			asked := &request{at: l.clock.now(), since: time.Time{}}
			for _, peer := range []string{"b-keeper", c.name} {
				l.catching.compared(replica.Compared{Peer: peer, Begun: l.clock.now(), Complete: true, Whole: whole || peer == c.name})
			}
			has, _ := l.catching.has(asked)
			ok <- has
			return nil
		})
		return <-ok
	}
	eventually(t, "a knows that the others are whole", func() bool { return counts(true) })
	equal(t, counts(false), false)
	d.start()
	d.becomesWhole()
}

// anAnswerAfterTheDamage has a program that asked before the damage, and whose
// copy compared with one node until then.
func anAnswerAfterTheDamage(t *testing.T, w *world) {
	b, c, d := w.nodes["b-keeper"], w.nodes["c-keeper"], w.nodes["d-keeper"]
	c.notify().durable(c.set("before", 1))
	b.sees("before", 1)
	w.net.split([]string{"b-keeper"}, []string{"a", "c-keeper", "d-keeper"}, true)
	asks := b.notify()
	asks.catchUp()
	b.spoil("before", 666)
	eventually(t, "b does not count", func() bool { return !b.saved().Whole })
	asks.staysOpen("b has nobody to compare with")
	d.stop()
	w.net.split([]string{"b-keeper"}, []string{"a", "c-keeper", "d-keeper"}, false)
	b.sees("before", 1)
	asks.staysOpen("b and c could both miss an edit that d has")
	d.start()
	asks.caughtUp()
	b.becomesWhole()
}

// TestAnUnsentEditThatIsDamaged has an edit that only one file has. The disk damages
// it, and the agent restarts before the program asks. Nobody can say then that the
// edit is durable, because every node gets the damaged contents.
func TestAnUnsentEditThatIsDamaged(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a", "b-keeper", "c-keeper")
	for _, m := range w.nodes {
		m.start().use()
	}
	for _, m := range w.nodes {
		m.becomesWhole()
	}
	a, others := w.nodes["a"], []string{"b-keeper", "c-keeper"}
	w.net.split([]string{"a"}, others, true)
	e := a.set("alone", 1)
	a.spoil("alone", 666)
	eventually(t, "the row is doubtful", func() bool {
		return a.number("SELECT liken_at < 0 FROM liken_sync_plays WHERE id = ?", "alone") == 1
	})
	a.stop()
	a.start()
	eventually(t, "the agent is ready", func() bool { return a.agentReady() == nil })
	asks := a.notify()
	asks.wait(e)
	w.net.split([]string{"a"}, others, false)
	got := asks.answer()
	w.nodes["b-keeper"].sees("alone", 666)
	if got.Durable != nil && len(got.Overwritten) == 0 {
		t.Errorf("the edit is reported as durable: %+v", got)
	}
}
