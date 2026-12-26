package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// harm changes the page where a table or an index begins. The agent and the
// programs of the node are not running a transaction meanwhile.
func (m *machine) harm(name string, change func(page []byte)) {
	t := m.w.t
	t.Helper()
	check(t, m.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
	path := filepath.Join(m.copyDir(), store.FileName)
	root := m.number(fmt.Sprintf("SELECT rootpage FROM sqlite_schema WHERE name = '%s'", name))
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	check(t, err)
	defer file.Close()
	page := make([]byte, pageBytes)
	at := int64(root-1) * int64(len(page))
	_, err = file.ReadAt(page, at)
	check(t, err)
	before := bytes.Clone(page)
	change(page)
	equal(t, bytes.Equal(page, before), false)
	_, err = file.WriteAt(page, at)
	check(t, err)
}

// TestDamageInsideAFile has damage that SQLite does not see when it opens
// the file. A read finds the first one, and only the check finds the second.
func TestDamageInsideAFile(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	w.pace.CheckIndexes = 200 * time.Millisecond
	w.pace.ScrubEach = time.Hour // It would find the damage too, and only sometimes first.
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.start().use()
	b.start().use()
	b.becomesWhole()
	var scenarios []scenario
	for _, tc := range []struct {
		name, part string
		change     func([]byte)
	}{
		{"a page of a table", "plays", func(page []byte) { page[0] = 0xff }},
		{"an entry of an index", "sqlite_autoindex_plays_1", func(page []byte) {
			copy(page, bytes.Replace(page, []byte("in-the-index"), []byte("in-the-indey"), 1))
		}},
	} {
		scenarios = append(scenarios, scenario{tc.name, func(t *testing.T, w *world) {
			b.notify().durable(b.set("in-the-index", 3))
			b.stop()
			b.harm(tc.part, tc.change)
			before := len(w.api.events.List())
			b.start()
			eventually(t, "the file was repaired", func() bool {
				for _, e := range w.api.events.List()[before:] {
					if e.Reason == "CopyDamaged" {
						return true
					}
				}
				return false
			})
			b.sees("in-the-index", 3)
			b.becomesWhole()
		}})
	}
	w.play(scenarios)
	eventually(t, "the metrics have the checks", func() bool {
		text := b.scrape()
		return strings.Contains(text, `sqlite_index_checks_total{database="progress",namespace="test",result="Damaged"} 1`) &&
			strings.Contains(text, `sqlite_index_checks_total{database="progress",namespace="test",result="Passed"}`)
	})
}

// TestACheckThatHoldsUpTheLog holds a check after its transaction began.
func TestACheckThatHoldsUpTheLog(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper", "b-keeper")
	w.pace.CheckIndexes = 200 * time.Millisecond
	a, b := w.nodes["a-keeper"], w.nodes["b-keeper"]
	a.checkLog, a.held, b.held = 64, make(chan struct{}), make(chan struct{})
	a.start().use()
	b.start().use()
	b.becomesWhole()
	<-a.held
	<-b.held
	asks := a.notify()
	for i := range 4 { // The copies go on while the check reads.
		check(t, a.exec("INSERT INTO plays(id, position) VALUES (? || hex(randomblob(60000)), 1)", fmt.Sprint(i)))
		asks.durable(a.set("while-it-reads", i))
	}
	b.sees("while-it-reads", 3)
	eventually(t, "the check ended", func() bool {
		return strings.Contains(a.scrape(), `sqlite_index_checks_total{database="progress",namespace="test",result="LogTooLarge"}`)
	})
	// The log of b has room, so its check ends with the copy.
	b.stop()
	wantMetrics(t, metricsText(b.agent.Load().metrics.registry), `sqlite_index_checks_total{database="progress",namespace="test",result="CopyClosed"} 1`)
}

// TestTheEndOfACheckWhenTheCopyCloses has a check that ends with an error at
// the time when the copy closes. Only damage leads to a repair.
func TestTheEndOfACheckWhenTheCopyCloses(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want finding
	}{
		{"it passed", nil, finding{}},
		{"it was stopped", errCopyClosed, finding{}},
		{"it failed", os.ErrPermission, finding{}},
		{"it found damage", store.ErrDamaged, finding{Text: store.ErrDamaged.Error(), Table: "plays"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &nodeAgent{state: newState(t), cfg: agentConfig{RunDir: t.TempDir()}, metrics: newMetrics(), databases: map[uid]*database{}}
			d := newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}})
			l := &live{d: d, gate: &gate{}, check: &indexCheck{stop: func(error) {}, done: make(chan indexResult, 1)}}
			l.check.done <- indexResult{table: "plays", tables: 1, err: tc.err}
			l.endCheck()
			equal(t, d.Finding, tc.want)
			saved, _ := a.state.read(d.uid) // A new agent repairs it too.
			equal(t, saved.Finding, tc.want)
			equal(t, l.check == nil, true)
		})
	}
}

// TestTheChecksGoOnAfterARestart has an agent that lives for one check at a
// time. Each life checks another table.
func TestTheChecksGoOnAfterARestart(t *testing.T) {
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	tables := a.number(`SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite%'`)
	equal(t, tables > 2, true)
	eventually(t, "the first check has its time", func() bool { return !a.saved().CheckAt.IsZero() })
	first := a.saved().CheckAt
	a.stop()
	a.start()
	a.set("between", 1)
	a.sees("between", 1)
	a.stop()
	equal(t, a.saved().CheckAt, first) // A restart does not put it off.

	for n := range tables {
		equal(t, len(a.saved().Checked), n)
		before := time.Now()
		a.changeSaved(func(f *facts) { f.CheckAt = before }) // The time comes while the agent is away.
		a.start()
		eventually(t, "a table that was not checked before has its check", func() bool { return len(a.saved().Checked) == n+1 })
		a.stop()
		equal(t, a.saved().CheckAt.After(before.Add(quick.CheckIndexes/time.Duration(tables)-time.Second)), true)
	}
}

// TestACheckThatEndsTheAgent has an agent that dies in the middle of each check, as
// one does that needs more memory than its pod may have.
func TestACheckThatEndsTheAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	a.set("row", 1)
	a.stop()
	a.changeSaved(func(f *facts) { f.CheckAt = time.Now() })
	for n := range mostCutChecks {
		a.held = make(chan struct{})
		a.start()
		<-a.held
		equal(t, a.saved().CheckAt.Before(time.Now()), true) // The next agent checks at once.
		copied := a.saved()
		note, err := os.ReadFile(state(a.path("state")).cutCheckFile(mustUID(databaseUID)))
		check(t, err)
		equal(t, strings.Contains(string(note), fmt.Sprintf(`"times":%d`, n+1)), true)
		a.stop() // An orderly end removes the note, and a crash does not.
		check(t, state(a.path("state")).save(copied))
		check(t, os.WriteFile(state(a.path("state")).cutCheckFile(mustUID(databaseUID)), note, 0o600))
	}
	a.held = nil
	a.start().use()
	w.api.hasEvent(t, "DatabaseCopy", w.api.copies(t)[a.name].Name, "IndexesNotChecked")
	eventually(t, "the other tables have their turn", func() bool { return len(a.saved().Checked) == 1 && a.saved().CheckAt.After(time.Now()) })
	a.sees("row", 1)
}

// TestACheckThatFails tries again soon, and not without end.
func TestACheckThatFails(t *testing.T) {
	a := &nodeAgent{state: newState(t), cfg: agentConfig{RunDir: t.TempDir(), Pace: agentPace{}.orDefaults()}, metrics: newMetrics(), databases: map[uid]*database{}}
	d := newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}})
	l := &live{d: d, gate: &gate{}}
	for n, wait := range []time.Duration{time.Minute, time.Minute, 24 * time.Hour, time.Minute} {
		times, err := a.state.beginCheck(d.uid, "plays")
		check(t, err)
		equal(t, times, n%mostCutChecks+1)
		before := time.Now()
		equal(t, l.record(indexResult{table: "plays", tables: 1, times: times, err: os.ErrPermission}), checkFailed)
		equal(t, d.CheckAt.Sub(before).Round(time.Second), wait)
	}
}

func TestTheTimeOfTheNextCheck(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	for _, tc := range []struct {
		name        string
		saved, want time.Time
	}{
		{"a new copy", time.Time{}, now.Add(time.Hour)},
		{"it is still ahead", now.Add(20 * time.Minute), now.Add(20 * time.Minute)},
		{"it came while the agent was away", now.Add(-time.Hour), now.Add(-time.Hour)},
		{"the clock was wrong", now.Add(48 * time.Hour), now.Add(time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &nodeAgent{state: newState(t), cfg: agentConfig{RunDir: t.TempDir(), Pace: agentPace{}.orDefaults()}, databases: map[uid]*database{}}
			l := &live{d: newDatabase(t.Context(), a, facts{UID: mustUID(databaseUID), Peers: map[string]bool{}, upkeep: upkeep{CheckAt: tc.saved}})}
			l.nextCheck(now)
			equal(t, l.checkAt, tc.want)
		})
	}
}

func readsAtOnce(string) error { return nil }

func TestOneIndexCheck(t *testing.T) {
	dir := t.TempDir()
	aFile(t, dir, `CREATE TABLE "it's"(k TEXT NOT NULL PRIMARY KEY, n INT CHECK (n > 0)); CREATE TABLE u(k);
		PRAGMA ignore_check_constraints = ON; INSERT INTO "it's" VALUES ('merged', -1)`)
	now := time.Now()
	r := checkOldest(t.Context(), dir, map[string]time.Time{"u": now}, readsAtOnce)
	check(t, r.err) // Only a merge can leave a row that a CHECK refuses.
	equal(t, r, indexResult{table: "it's", tables: 2})
	r = checkOldest(t.Context(), dir, map[string]time.Time{"u": now, "it's": now.Add(1)}, readsAtOnce)
	equal(t, r, indexResult{table: "u", tables: 2})

	ctx, cancel := context.WithCancel(t.Context())
	r = checkOldest(ctx, dir, nil, func(string) error { cancel(); return nil })
	equal(t, errors.Is(r.err, sqlite3.INTERRUPT), true)
}
