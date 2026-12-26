package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// TestWhatTheAgentRemembersIsWhatTheFileHas compares the two on a real file of a copy
// whose every edit two other durable copies have.
func TestWhatTheAgentRemembersIsWhatTheFileHas(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		harm func(m *machine)
		want bool
	}{
		{"a healthy file", func(*machine) {}, true},
		{"only an index", (*machine).breakOnlyTheIndex, true},
		{"an index, and the version of a row", func(m *machine) { m.breakIndex("row-050") }, false},
		{"one edit more", func(m *machine) { m.set("later", 1) }, false},
		{"a row that no trigger saw", func(m *machine) {
			check(m.w.t, m.exec("DROP TRIGGER liken_insert_plays"))
			check(m.w.t, m.exec("INSERT INTO plays(id, position) VALUES ('unseen', 1)"))
		}, false},
		{"a page of the table", func(m *machine) { m.breakPage("row-050") }, false},
		{"the header", (*machine).breakHeader, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "a-keeper", "b-keeper", "c-keeper")
			for _, m := range w.nodes {
				m.start().use()
			}
			b := w.nodes["b-keeper"]
			check(t, b.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 120) INSERT INTO plays(id, position) SELECT printf('row-%03d-x', i), i FROM n`))
			b.set("deleted", 1)
			check(t, b.exec("DELETE FROM plays WHERE id = 'deleted'"))
			w.nodes["a-keeper"].sees("deleted", -1)
			b.hasCondition(sqlite.SafeToEvict, "True", "HeldElsewhere")
			eventually(t, "every row has its checksum", func() bool { return b.number("SELECT count(*) FROM liken_sync_plays WHERE liken_sealed <> 1") == 0 })
			eventually(t, "the agent remembers all of it", func() bool { return b.remembered().Contents == b.contents() })
			b.stop()
			equal(t, b.saved().Held[presentFile], b.remembered()) // On the disk too, for a reboot.
			check(t, b.exec("PRAGMA wal_checkpoint(TRUNCATE)"))
			tc.harm(b)

			schema, err := store.ReadSchema(t.Context(), firstSchema)
			check(t, err)
			into, err := store.Open(t.Context(), store.Options{Dir: t.TempDir(), Schema: schema, BootID: b.boot})
			check(t, err)
			defer into.Close()
			found, err := store.Salvage(t.Context(), b.copyDir(), into)
			check(t, err)
			d := &database{agent: &nodeAgent{cfg: agentConfig{BootID: b.boot}}, upkeep: b.saved().upkeep}
			equal(t, d.isHeld(presentFile, b.copyDir(), found), tc.want)
		})
	}
}

// breakOnlyTheIndex leaves out the table with the versions, which has the keys in pages
// of the same kind.
func (m *machine) breakOnlyTheIndex() {
	page := m.number("SELECT rootpage FROM sqlite_schema WHERE name = 'sqlite_autoindex_plays_1'")
	name := filepath.Join(m.copyDir(), store.FileName)
	data, err := os.ReadFile(name)
	check(m.w.t, err)
	var change func(number int)
	change = func(number int) {
		index := data[(number-1)*pageBytes : number*pageBytes]
		if index[0] == 0x02 { // It is above others.
			change(int(binary.BigEndian.Uint32(index[8:])))
			for i := range int(binary.BigEndian.Uint16(index[3:])) {
				change(int(binary.BigEndian.Uint32(index[binary.BigEndian.Uint16(index[12+2*i:]):])))
			}
		}
		copy(index, bytes.ReplaceAll(index, []byte("row-050-x"), []byte("row-050-y")))
	}
	change(page)
	check(m.w.t, os.WriteFile(name, data, 0o600))
	if checkFile(m.w.t.Context(), m.copyDir(), "PRAGMA integrity_check") == nil {
		m.w.t.Fatal("the index is not damaged")
	}
}

// contents are those that the core counts now.
func (m *machine) contents() (c replica.Contents) {
	done := make(chan struct{})
	m.ask(func(l *live) error { c = l.copy.Contents(); close(done); return nil })
	<-done
	return c
}

// remembered is the proof in the memory of the node.
func (m *machine) remembered() held {
	a := &nodeAgent{cfg: agentConfig{RunDir: m.path("run")}}
	return a.loadUpkeep(facts{UID: mustUID(databaseUID)}).Held[presentFile]
}

// TestTheProofForADamagedFile has each reason to doubt.
func TestTheProofForADamagedFile(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, store.FileName+"-wal")
	was := replica.Contents{Site: 7, Seq: 40, Rows: replica.Sum{1}, Lost: replica.Sum{2}}
	later := was
	later.Seq++
	for _, tc := range []struct {
		name  string
		boot  string // of the proof
		log   bool
		found store.Salvaged
		want  bool
	}{
		{"the same contents", "now", false, store.Salvaged{Contents: was, ContentsKnown: true}, true},
		{"after a reboot", "before", true, store.Salvaged{Contents: was, ContentsKnown: true}, true},
		{"after a reboot without the log", "before", false, store.Salvaged{Contents: was, ContentsKnown: true}, false},
		{"one edit more", "now", true, store.Salvaged{Contents: later, ContentsKnown: true}, false},
		{"contents that can be wrong", "now", true, store.Salvaged{Contents: was}, false},
		{"an edit without a checksum", "now", true, store.Salvaged{Contents: was, ContentsKnown: true, LeftOut: 1}, false},
		{"no time for the rest", "now", true, store.Salvaged{Contents: was, ContentsKnown: true, Stopped: true}, false},
		{"a block that the disk did not give", "now", true, store.Salvaged{Contents: was, ContentsKnown: true, Unreadable: store.Unreadable{Log: 4096}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.log {
				check(t, os.WriteFile(log, nil, 0o600))
				defer os.Remove(log)
			}
			d := &database{agent: &nodeAgent{cfg: agentConfig{BootID: "now"}}, upkeep: upkeep{Held: map[string]held{"1": {was, tc.boot}}}}
			equal(t, d.isHeld("1", dir, tc.found), tc.want)
			equal(t, d.isHeld("2", dir, tc.found), false) // No proof is known.
		})
	}
}

// TestWhichProofsStay has one of a damaged file that is gone.
func TestWhichProofsStay(t *testing.T) {
	a := &nodeAgent{state: newState(t), cfg: agentConfig{BootID: "now"}}
	d := &database{agent: a, uid: mustUID(databaseUID), upkeep: upkeep{Held: map[string]held{presentFile: {}, "1000": {}, "2000": {}}}}
	for _, since := range []string{"2000", "3000"} {
		check(t, os.Mkdir(filepath.Join(a.state.kept(), since+"."+databaseUID+"."+unreadFile), 0o700))
	}
	d.keepHeld("3000")
	var keys []string
	for key := range d.Held {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	equal(t, keys, []string{presentFile, "2000", "3000"})
}
