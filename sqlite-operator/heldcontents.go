package main

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/replica"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// A damaged file has to stay while it can have the only copy of an edit. There is a
// proof that it has none: enough durable copies had everything that this copy had at
// a moment, and the file still has exactly the contents of that moment. So the agent
// remembers what the copy had each time when the durable copies had it too.

// held names those contents, and the boot in which the agent saw them.
type held struct {
	replica.Contents
	Boot string `json:"boot"`
}

// presentFile is the key for the file of the copy. The others are the damaged files
// in kept/, by the time in their name.
const presentFile = ""

// heldQuiet is how long the contents stay the same before they go to the disk. The
// memory of the node has them at once, and a power cut takes that. So a program that
// writes all the time costs one additional write of the disk in heldLongest.
const heldQuiet = time.Minute

// heldLongest is the most that a program can put this off by writing all the time.
const heldLongest = 10 * time.Minute

// remember notes what the durable copies have, too. The core counts a row only after
// it has computed its checksum, so an early note can lack rows. It then fits no file,
// and the next one comes with the checksums.
func (l *live) remember(contents replica.Contents) {
	now := held{contents, l.d.agent.cfg.BootID}
	if l.d.Held[presentFile] == now {
		return
	}
	l.d.Held[presentFile] = now
	l.saveSoon()
	if err := l.d.agent.saveUpkeep(l.d.uid, l.d.upkeep); err != nil {
		l.d.log.Warn("Could not save the upkeep of a copy in memory", "error", err)
	}
}

// saveSoon is for each change of what saveHeld saves.
func (l *live) saveSoon() {
	now := time.Now()
	if l.heldAt.IsZero() {
		l.heldSince = now
	}
	l.heldAt = now.Add(heldQuiet)
	if last := l.heldSince.Add(heldLongest); last.Before(l.heldAt) {
		l.heldAt = last
	}
}

// saveHeld puts it on the disk when nothing changed for a while.
func (l *live) saveHeld(now time.Time) {
	if !l.heldAt.IsZero() && !now.Before(l.heldAt) {
		l.heldAt = time.Time{}
		l.d.saveUpkeep()
	}
}

// keepHeld takes the proof along when a damaged file goes to kept/, and forgets the
// ones of files that are gone from there. The proof of the present file stays, because
// the next try to repair it can need it. When the copy has new contents, those get a
// proof of their own.
func (d *database) keepHeld(since string) {
	if h, known := d.Held[presentFile]; known {
		d.Held[since] = h
	}
	files, err := d.agent.state.damagedFiles(d.uid, unreadFile)
	if err != nil {
		return
	}
	maps.DeleteFunc(d.Held, func(key string, _ held) bool {
		return key != presentFile && !slices.ContainsFunc(files, func(f keptFile) bool { return f.since == key })
	})
}

// isHeld reports whether the damaged files in dir have nothing that the durable
// copies lacked. Each doubt means no.
//
// After a reboot, a log that is missing can have had commits, and a person can still
// have it. In the same boot, the agent would have seen them.
func (d *database) isHeld(key, dir string, found store.Salvaged) bool {
	h, known := d.Held[key]
	if !known || !found.ContentsKnown || found.Contents != h.Contents ||
		found.LeftOut > 0 || found.Stopped || found.Unreadable != (store.Unreadable{}) {
		return false
	}
	if h.Boot == d.agent.cfg.BootID {
		return true
	}
	_, err := os.Stat(filepath.Join(dir, store.FileName+"-wal"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		d.log.Error("Looking for the log of a damaged file", "directory", dir, "error", err)
	}
	return err == nil
}
