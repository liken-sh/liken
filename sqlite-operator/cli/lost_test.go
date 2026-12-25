package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func lostRecord(sum int, at int64, key string, dead int, contents string, site int64, reason string) string {
	return fmt.Sprintf(`INSERT INTO liken_lost(day, reason, table_name, key, dead, contents, at, site, n, sum, row)
		VALUES (20000, '%s', 'plays', '%s', %d, '%s', %d, %d, 5, x'%02x', x'');`, reason, key, dead, contents, at, site, sum)
}

// lostWorld has three copies. The first two know the same loss.
func lostWorld(t *testing.T) *world {
	const site1, site2, elsewhere = 5077331094372291473, 5077331094372291474, 5077331094372291475
	w := newWorld(t)
	both := lostRecord(1, 1766580000123, `["film-1"]`, 0, `{"position":7,"cover":{"blob":"00ff"}}`, site2, "LostToLaterEdit")
	first, _ := w.copy(fmt.Sprintf(`INSERT INTO liken_sites VALUES (%d);`, int64(site1)) + both +
		lostRecord(2, 1766570000000, `["film-2"]`, 1, `{}`, site1, "LostToLaterEdit"))
	second, _ := w.copy(fmt.Sprintf(`INSERT INTO liken_sites VALUES (%d);`, int64(site2)) + strings.ReplaceAll(both, "LostToLaterEdit", "LostSameStamp") +
		lostRecord(3, 1766590000000, `["film-3"]`, 0, `{"position":1.0}`, elsewhere, "LostDamaged"))
	w.keeper("node-1", true, first)
	w.keeper("node-2", true, second)
	return w
}

func TestLostAsATable(t *testing.T) {
	w := lostWorld(t)
	w.keeper("node-3", false, "")
	w.agentOn("node-4", "")
	out, said, err := w.run("", "lost", "progress")
	check(t, err)
	want := `EDITED                     TABLE   KEY          NODE                       REASON            CONTENTS
2025-12-24T09:53:20.000Z   plays   ["film-2"]   node-1                     LostToLaterEdit   deleted
2025-12-24T12:40:00.123Z   plays   ["film-1"]   node-2                     LostSameStamp     {"position":7,"cover":{"blob":"00ff"}}
2025-12-24T15:26:40.000Z   plays   ["film-3"]   site 5077331094372291475   LostDamaged       {"position":1.0}
`
	if out != want {
		t.Errorf("the table is\n%s\nwant\n%s", out, want)
	}
	wantSaid := "Did not read the copy of the node node-3: its keeper keeper-node-3 is not ready\n" +
		"Did not read the copy of the node node-4: it has no keeper. Read it with --node node-4\n"
	if said != wantSaid {
		t.Errorf("the plugin said\n%s\nwant\n%s", said, wantSaid)
	}
}

func TestLostAsJSON(t *testing.T) {
	w := lostWorld(t)
	out, _, err := w.run("", "lost", "progress", "-o", "json", "--node", "node-1")
	check(t, err)
	want := `[
  {
    "edited": "2025-12-24T09:53:20.000Z",
    "table": "plays",
    "key": [
      "film-2"
    ],
    "node": "node-1",
    "site": "5077331094372291473",
    "reason": "LostToLaterEdit",
    "deleted": true,
    "contents": {}
  },
  {
    "edited": "2025-12-24T12:40:00.123Z",
    "table": "plays",
    "key": [
      "film-1"
    ],
    "site": "5077331094372291474",
    "reason": "LostToLaterEdit",
    "deleted": false,
    "contents": {
      "position": 7,
      "cover": {
        "blob": "00ff"
      }
    }
  }
]
`
	if out != want {
		t.Errorf("the JSON is\n%s\nwant\n%s", out, want)
	}
}

func TestLostWhenOneCopyCannotBeRead(t *testing.T) {
	w := lostWorld(t)
	w.dirs["keeper-node-1"] = t.TempDir()
	out, said, err := w.run("", "lost", "progress")
	check(t, err)
	if strings.Contains(out, "film-2") || !strings.Contains(out, "film-3") || !strings.Contains(said, "Did not read the copy of the node node-1: ") || !strings.Contains(said, "no copy") {
		t.Errorf("the plugin printed %s, and said %s", out, said)
	}
	w.dirs["keeper-node-2"] = t.TempDir()
	_, _, err = w.run("", "lost", "progress")
	failsWith(t, err, "node-1", "node-2", "no copy")
}

// marker is what stays of a lost record that nobody can read.
func marker(sum int, table string) string {
	return strings.ReplaceAll(lostRecord(sum, 20000*86400000, "[]", 0, "{}", 0, "LostUnreadable"), "plays", table)
}

// TestLostRecordsThatNobodyCanRead has the marker of a record that another copy
// can read, and one that both copies have.
func TestLostRecordsThatNobodyCanRead(t *testing.T) {
	w := newWorld(t)
	first, _ := w.copy(marker(1, "plays") + marker(2, "plays") + marker(3, "plays"))
	second, _ := w.copy(lostRecord(1, 1766580000123, `["film-1"]`, 0, `{"position":7}`, 5, "LostToLaterEdit") + marker(2, "plays") + marker(4, ""))
	w.keeper("node-1", true, first)
	w.keeper("node-2", true, second)
	out, _, err := w.run("", "lost", "progress")
	check(t, err)
	want := `EDITED                     TABLE     KEY          NODE      REASON            CONTENTS
unknown                    unknown   unknown      unknown   LostUnreadable    damaged, found on 2024-10-04
unknown                    plays     unknown      unknown   LostUnreadable    damaged, found on 2024-10-04
unknown                    plays     unknown      unknown   LostUnreadable    damaged, found on 2024-10-04
2025-12-24T12:40:00.123Z   plays     ["film-1"]   site 5    LostToLaterEdit   {"position":7}
`
	if out != want {
		t.Errorf("the table is\n%s\nwant\n%s", out, want)
	}
	out, _, err = w.run("", "lost", "progress", "-o", "json", "--node", "node-2")
	check(t, err)
	want = `[
  {
    "table": "",
    "reason": "LostUnreadable",
    "found": "2024-10-04"
  },
  {
    "table": "plays",
    "reason": "LostUnreadable",
    "found": "2024-10-04"
  },
  {
    "edited": "2025-12-24T12:40:00.123Z",
    "table": "plays",
    "key": [
      "film-1"
    ],
    "site": "5",
    "reason": "LostToLaterEdit",
    "deleted": false,
    "contents": {
      "position": 7
    }
  }
]
`
	if out != want {
		t.Errorf("the JSON is\n%s\nwant\n%s", out, want)
	}
}

func TestLostWithoutARecord(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy("")
	w.keeper("node-1", true, dir)
	out, _, err := w.run("", "lost", "progress", "-o", "json")
	check(t, err)
	if out != "[]\n" {
		t.Errorf("the output is %q", out)
	}
}

func TestTheReasonOfAnUnreadableRecord(t *testing.T) {
	if lostUnreadable != replica.LostUnreadable {
		t.Errorf("the CLI looks for %q, and the copies write %q", lostUnreadable, replica.LostUnreadable)
	}
}

// TestTheContentsOfADamagedRow has a version whose time the core counts down, so
// that every edit replaces it.
func TestTheContentsOfADamagedRow(t *testing.T) {
	w := newWorld(t)
	first, _ := w.copy(lostRecord(1, -1766580000123, `["film-1"]`, 0, `{"position":666}`, 5, "LostDamaged") +
		lostRecord(2, 1766570000000, `["film-2"]`, 0, `{"position":7}`, 5, "LostDamaged"))
	w.keeper("node-1", true, first)
	out, _, err := w.run("", "lost", "progress")
	check(t, err)
	want := `EDITED                     TABLE   KEY          NODE     REASON        CONTENTS
2025-12-24T09:53:20.000Z   plays   ["film-2"]   site 5   LostDamaged   {"position":7}
2025-12-24T12:40:00.123Z   plays   ["film-1"]   site 5   LostDamaged   damaged, {"position":666}
`
	if out != want {
		t.Errorf("the table is\n%s\nwant\n%s", out, want)
	}
	out, _, err = w.run("", "lost", "progress", "-o", "json")
	check(t, err)
	if !strings.Contains(out, `"damaged": true,
    "found": "2025-12-24T12:40:00.123Z"`) || strings.Count(out, `"edited"`) != 1 || strings.Count(out, `"damaged"`) != 1 {
		t.Errorf("the JSON is\n%s", out)
	}
}
