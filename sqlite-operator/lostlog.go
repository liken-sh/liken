package main

import (
	"maps"
	"path/filepath"
	"strings"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// A damaged file can also have lost its log, or the end of it, with the newest edits.
// Nothing in the files shows that. But before a message or an answer leaves, the agent
// writes to /run how many edits the copy has, so a file with fewer is an older one. A
// reboot empties /run, so the disk gets the number too, at a quiet moment. The edits
// between that moment and a power cut are in no number.

// reached is that number for the present file. When a repair has begun to empty the
// file, the number is about the one that was set aside before.
func (d *database) reached() (int64, error) {
	if d.Finding.Emptying {
		return 0, nil
	}
	return d.lastSeq()
}

// lastSeq is the highest one of the numbers. The disk has every edit that they count,
// because the file is synced first. The list of the checksums names the last edits, and
// it is on the disk before they leave.
func (d *database) lastSeq() (int64, error) {
	seq, err := d.recorded().Read()
	seq = max(seq, d.Reached[presentFile])
	rows, _ := d.agent.state.loadUnsealed(d.uid) // An error keeps the copy closed later. See logic.
	for _, r := range rows {
		seq = max(seq, r.Seq)
	}
	return seq, err
}

// noteReached is for each number that goes to /run.
func (l *live) noteReached(seq int64) {
	l.d.Reached[presentFile] = seq
	l.saveSoon()
}

// restartReached is for a file that has fewer edits than the last one, or none. The
// disk gets that at once, because a number that is too high would name a healthy file
// an older one after each reboot.
func (d *database) restartReached(seq int64) {
	if d.Reached[presentFile] > seq {
		d.Reached[presentFile] = seq
		d.saveUpkeep()
	}
}

// keepReached takes the number along when a damaged file goes to kept/, because the
// new copy begins at zero.
func (d *database) keepReached(since string, reached int64) {
	if reached > 0 {
		d.Reached[since] = reached
	}
	if files, err := d.agent.state.damagedFiles(d.uid, unreadFile); err == nil {
		there := map[string]bool{}
		for _, f := range files {
			there[f.since] = true
		}
		maps.DeleteFunc(d.Reached, func(key string, _ int64) bool { return key != presentFile && !there[key] })
	}
}

// passReached gives the number to the newer file of two that are the same, before the
// older one goes. When the repair had begun to empty the copy, the newer one has none.
func (d *database) passReached(from keptFile, to string) {
	since, _, _ := strings.Cut(filepath.Base(to), ".")
	if reached := d.Reached[from.since]; reached > d.Reached[since] {
		d.Reached[since] = reached
		d.saveUpkeep()
	}
}

// wentBack reports whether a damaged file lacks edits that the copy had.
func (d *database) wentBack(f keptFile, found store.Salvaged) bool {
	return found.Contents.Seq > 0 && found.Contents.Seq < d.Reached[f.since]
}

// uncounted reports whether the page with that number is damaged, or the disk does not
// give it. Then the file can lack edits, and nothing shows it.
func (d *database) uncounted(f keptFile, found store.Salvaged) bool {
	return found.Contents.Seq == 0 && d.Reached[f.since] > 0
}
