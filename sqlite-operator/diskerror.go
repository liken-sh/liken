package main

import (
	"errors"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// A disk that cannot read a page says nothing about the rows on it, so it is no
// damage, and a refill would lose the edits that no other node has. The agent
// opens the copy again and again, and a person looks at the disk.
//
// The copy can work between two of these errors, because only one page is bad. The
// daily check reads each table once in a period, so the condition DiskFailed stays
// until a bit more than that has passed without an error.

// diskError is an error of the disk, with the time.
type diskError struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

const diskFailedMessage = "SQLite could not read or write a file of the copy. The agent keeps the file and goes on trying, and the kernel log of the node can name the disk. " +
	"The manual says how to replace a copy: https://liken.sh/sqlite/docs/guides/damaged-copy/. The error: "

func (e diskError) lasts(pace agentPace, now time.Time) bool { return e.until(pace).After(now) }

func (e diskError) until(pace agentPace) time.Time {
	if e.At.IsZero() {
		return time.Time{}
	}
	return e.At.Add(pace.CheckIndexes + pace.CheckIndexes/24)
}

func isDiskError(err error) bool {
	return errors.Is(err, sqlite3.IOERR) || errors.Is(err, unix.EIO) || errors.Is(err, unix.EROFS)
}

// noteDiskError remembers an error of the disk. Every retry of a copy that stays
// closed gives one, so the disk gets the time at most once in a while.
func (d *database) noteDiskError(err error) {
	if !isDiskError(err) || d.agent.space.isFull(err) {
		return
	}
	now, before := time.Now().UTC(), d.DiskError
	text := firstLetters(err.Error(), 500)
	if text == before.Text && now.Sub(before.At) < d.agent.cfg.Pace.CheckIndexes/24 && !now.Before(before.At) {
		return
	}
	d.DiskError = diskError{now, text}
	d.saveUpkeep()
	d.showDiskError()
}

// showDiskError reports it now, and again when the time is over.
func (d *database) showDiskError() {
	left := time.Until(d.DiskError.until(d.agent.cfg.Pace))
	if left <= 0 {
		return
	}
	d.board.update(func(s *shown) { s.disk = d.DiskError })
	nudge(d.publish)
	d.forgetDiskError()
	d.diskGood = time.AfterFunc(left+time.Millisecond, func() { nudge(d.publish) })
}

// recallDiskError takes the error from the object, once after each start of the agent. A
// disk that takes no write at all cannot keep it. The object has no time of the last one,
// so the time without an error begins now.
func (d *database) recallDiskError(o *sqlite.DatabaseCopy) {
	if d.recalled {
		return
	}
	d.recalled = true
	said, _ := conditions.Find(o.Status.Conditions, sqlite.DiskFailed)
	now := time.Now()
	if said.Status != conditions.True || d.board.read().disk.lasts(d.agent.cfg.Pace, now) {
		return
	}
	last := diskError{now.UTC(), strings.TrimPrefix(said.Message, diskFailedMessage)}
	d.board.update(func(s *shown) { s.disk = last })
	d.box.do(func(l *live) error {
		if l.d.DiskError.At.Before(last.At) {
			l.d.DiskError = last
			l.d.saveUpkeep() // The next start does not begin the time again.
			l.d.showDiskError()
		}
		return nil
	})
}

// forgetDiskError also runs when the copy ends, so that nothing holds its memory for
// a day.
func (d *database) forgetDiskError() {
	if d.diskGood != nil {
		d.diskGood.Stop()
	}
}

// firstLetters keeps a message readable when an error repeats a long text.
func firstLetters(text string, most int) string {
	if r := []rune(text); len(r) > most {
		return string(r[:most]) + "..."
	}
	return text
}
