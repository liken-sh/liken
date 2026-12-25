package main

import (
	"strings"
	"testing"
)

// TestTheKeepersOfTwoPlacements are on one node and share its copy.
func TestTheKeepersOfTwoPlacements(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy(lostRecord(1, 1766580000123, `["film-1"]`, 0, `{"position":7}`, 5, "LostToLaterEdit"))
	w.keeper("node-1", true, dir)
	w.keeper("node-1", true, dir)
	out, said, err := w.run("", "lost", "progress")
	check(t, err)
	if strings.Count(out, "film-1") != 1 || said != "" {
		t.Errorf("the plugin printed %q, and said %q", out, said)
	}
	// The records, the sites, the tables, and the versions of the lost rows.
	if n := len(w.readFrom()); n != 4 {
		t.Errorf("the plugin asked %d times, want 4 times and only one of the keepers", n)
	}
}

// TestTheNodesAreUnknown has a person who may not list the DatabaseCopies. What
// the keepers have is still there.
func TestTheNodesAreUnknown(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy(lostRecord(1, 1766580000123, `["film-1"]`, 0, `{"position":7}`, 5, "LostToLaterEdit"))
	w.keeper("node-1", true, dir)
	w.forbidCopies = true
	out, said, err := w.run("", "lost", "progress")
	check(t, err)
	if !strings.Contains(out, "film-1") || !strings.Contains(said, "The nodes without a keeper are unknown") {
		t.Errorf("the plugin printed %q, and said %q", out, said)
	}
}

// TestARecordThatIsNotJSON has text that somebody wrote into the file. The output
// stays valid JSON.
func TestARecordThatIsNotJSON(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy(lostRecord(1, 1766580000123, `film-1`, 0, `{"position":`, 5, "LostToLaterEdit"))
	w.keeper("node-1", true, dir)
	out, _, err := w.run("", "lost", "progress", "-o", "json")
	check(t, err)
	if !strings.Contains(out, `"key": "film-1"`) || !strings.Contains(out, `"contents": "{\"position\":"`) {
		t.Errorf("the output is %s", out)
	}
}
