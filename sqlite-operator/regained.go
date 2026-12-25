package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// SQLite ends a log at its first damaged place, and forgets the commits after it. The store
// takes them back when it opens the file. It works on a copy of the log beside the database.
// Until the agent has moved or read such a copy, it can have the only edits, so SafeToRemove
// is false meanwhile.

const laterLog = store.FileName + "-later-"

// readOfLog begins the key of such a log in upkeep.Rereads.
const readOfLog = "log "

// laterLogs are the copies of a log that the store did not read to the end.
func (s state) laterLogs(u uid) (logs []keptFile, err error) {
	entries, err := readDir(s.copyDir(u))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	for _, entry := range entries {
		if since, is := strings.CutPrefix(entry.Name(), laterLog); is {
			logs = append(logs, keptFile{filepath.Join(s.copyDir(u), entry.Name()), readOfLog + since, unreadFile})
		}
	}
	return logs, err
}

// regained tells what the store took back, and brings a log that a person can need to kept/.
func (d *database) regained(r *store.Regained) error {
	if err := d.readLaterLogs(r); err != nil || r == nil {
		return err
	}
	var kept []string
	for _, log := range r.Kept {
		if r.Unfinished {
			break // The next read can bring back more.
		}
		to, err := d.agent.state.keepLog(log, d.uid, time.Now())
		if err != nil {
			return fmt.Errorf("keeping a damaged log: %w", err)
		}
		kept = append(kept, to)
	}
	d.log.Warn("Read the edits after a damaged place of the log", "rows", r.Rows, "doubtful", r.Doubtful, "leftOut", r.LeftOut, "lostRecords", r.Lost,
		"powerCut", r.PowerCut, "unfinished", r.Unfinished, "kept", kept, "problems", r.Problems)
	switch {
	case logDamaged(r):
		d.warn("LogDamaged", damagedLog(r, kept))
	case r.NotShown > 0:
		d.note("EditsPossiblyLost", fmt.Sprintf("At least %d edits at the end of the log are not in the copy, and are possibly lost. The log looks as if a program ended during a commit, and then nothing is lost. A damaged log can look the same, and then edits that no other node has can be missing", r.LeftOut))
	case r.LeftOut > 0:
		d.note("EditsOfAPowerCut", fmt.Sprintf("The machine stopped before the last edits were on the disk, and at least %d of them are gone. A program that waited until its edits were durable lost nothing. A program that did not wait can have lost its last commits", r.LeftOut))
	}
	for _, alert := range r.Alerts {
		d.agent.metrics.alert(d, string(alert.Kind))
	}
	return nil
}

// logDamaged is whether the Event LogDamaged tells about the log.
func logDamaged(r *store.Regained) bool { return r != nil && !r.PowerCut }

// provesNothingMissing is whether the copy has every edit that it had, as far as the store can tell.
func provesNothingMissing(r *store.Regained) bool {
	return r == nil || !logDamaged(r) && r.NotShown == 0
}

func damagedLog(r *store.Regained, kept []string) string {
	message := fmt.Sprintf("A part of the log of the copy was damaged. Edits from after that place that are back: %d", r.Rows)
	if r.Doubtful > 0 {
		message += fmt.Sprintf(". Edits that nobody can check, which count less than each other version of their row: %d", r.Doubtful)
	}
	if r.LeftOut > 0 {
		message += fmt.Sprintf(". Edits that did not come back: at least %d", r.LeftOut)
	}
	// The store counts only edits of which it finds something.
	message += ". Edits that were in the damaged part, and that no other node has, can be missing"
	if len(kept) > 0 {
		message += ". The damaged log stays on the node, because it can have the only copy of them: " + short(kept)
	}
	if r.Unfinished {
		message += ". The agent could not read all of the log, and reads it again after an hour or later, and after a reboot"
	}
	return message
}

// readLaterLogs puts the next read of an unfinished log off. The others are gone.
func (d *database) readLaterLogs(r *store.Regained) error {
	logs, err := d.agent.state.laterLogs(d.uid)
	if err != nil {
		return err
	}
	there := map[string]bool{}
	for _, log := range logs {
		if there[log.since] = true; r != nil && r.Unfinished {
			delete(d.readable, log.since)
			d.readLater(log.since)
		}
	}
	maps.DeleteFunc(d.Rereads, func(since string, _ nextRead) bool { return strings.HasPrefix(since, readOfLog) && !there[since] })
	return nil
}

// keepLog moves a log to a directory of its own in kept/. The directory is there first, and
// its name holds back SafeToRemove, so the log is in no moment at a place that nobody looks
// at. After a crash between the two steps, the log goes into the empty directory.
func (s state) keepLog(log string, u uid, now time.Time) (string, error) {
	files, err := s.damagedFiles(u, incompleteFile)
	if err != nil {
		return "", err
	}
	dir := ""
	for _, f := range files {
		if entries, err := readDir(f.dir); err == nil && len(entries) == 0 {
			dir = f.dir
		}
	}
	if dir == "" {
		empty, err := os.MkdirTemp(s.scratch(), "log-")
		if err != nil {
			return "", err
		}
		if dir, err = s.keep(empty, u, incompleteFile, now); err != nil {
			return "", err
		}
		if err := syncDir(s.kept()); err != nil {
			return "", err
		}
	}
	if err := rename(log, filepath.Join(dir, store.FileName+"-wal")); err != nil {
		return "", err
	}
	return dir, errors.Join(syncDir(dir), syncDir(filepath.Dir(log)))
}
