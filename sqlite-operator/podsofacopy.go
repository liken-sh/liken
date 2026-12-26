package main

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// SafeToRemove can say True only from a count that began after the last moment at which a
// pod could write to the copy. A pod can mount, write, and end while the copy is busy, or
// before its next count is due, so each mount makes every earlier count worthless. What
// the agent cannot read counts as a pod that writes.

// hiddenMessage is for a pod that only the lock or a record that nobody can read shows.
const hiddenMessage = "A pod can have the copy mounted and write to it. The agent cannot read a record of the plugin in the directory mounts, or the plugin holds the copy without a record. The log of the agent names the record"

// lastPod is whether a pod can write to the copy now, and otherwise the last moment at
// which one could. hidden is whether the agent only cannot rule it out.
func (d *database) lastPod() (now, hidden bool, last time.Time) {
	held := d.heldByPlugin()
	a := d.agent
	a.mu.Lock()
	defer a.mu.Unlock()
	if hidden = held || a.unread != ""; hidden || d.hidden {
		d.hadPod = time.Now() // When it is over, it ended after the look before this one.
	}
	d.hidden = hidden
	last = d.hadPod
	for _, at := range d.mountAsked {
		if end := at.Add(a.cfg.Pace.Asked); end.After(last) {
			last = end
		}
	}
	now = a.mounted[d.uid] || last.After(time.Now())
	return now || hidden, hidden && !now, last
}

// heldByPlugin asks for the lock without taking it, because a mount that comes at the
// same moment would fail.
func (d *database) heldByPlugin() bool {
	dir, err := identityAt(d.dir())
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	var file *os.File
	if err == nil {
		file, err = os.OpenFile(filepath.Join(d.agent.cfg.StateDir, copyLocks), os.O_RDONLY|unix.O_NOFOLLOW, 0)
	}
	if errors.Is(err, os.ErrNotExist) {
		return false // The plugin has not locked anything yet.
	}
	if err == nil {
		defer file.Close()
		d.own.mu.Lock()
		defer d.own.mu.Unlock()
		if d.own.held {
			return false // Nobody else can have it.
		}
		lock := lockOf(dir, exclusive)
		err = unix.FcntlFlock(file.Fd(), unix.F_OFD_GETLK, &lock)
		if err == nil {
			return lock.Type != unix.F_UNLCK
		}
	}
	d.log.Warn("Could not look whether the plugin holds the copy", "error", err)
	return true
}

// checkSafe takes back a True that the count on the board cannot prove. Only the
// goroutine that writes the DatabaseCopy uses it.
func (d *database) checkSafe(s *shown) {
	now, hidden, last := d.lastPod()
	s.mounted, s.hidden = now, hidden
	if hidden {
		// Nothing announces the end of the lock.
		d.look = again(d.look, d.agent.cfg.Pace.Again, func() { nudge(d.publish) })
	}
	if s.safe && !now && !s.safeAt.After(last) {
		d.box.do(func(l *live) error { l.dirty = true; return nil })
		s.safe = false
	}
	s.safe = s.safe && !now
}

// again starts the timer, or starts it anew.
func again(t *time.Timer, after time.Duration, f func()) *time.Timer {
	if t == nil {
		return time.AfterFunc(after, f)
	}
	t.Reset(after)
	return t
}

// sawMounts notes what readMounts found, before the records change what the agent knows.
// It needs the lock. unread is the record that it could not read, or empty.
func (a *nodeAgent) sawMounts(mounted map[uid]bool, unread string, err error) {
	for u, d := range a.databases {
		if a.mounted[u] || mounted[u] || a.unread != "" || unread != "" {
			d.hadPod = time.Now()
		}
	}
	if unread != a.unread && unread != "" {
		slog.Error("Could not read the record of a mount. Until the agent can, no copy of this node says SafeToRemove", "file", unread, "error", err)
	}
	a.unread = unread
	if unread != "" {
		// The file system does not announce the end of an error.
		a.readAgain = again(a.readAgain, a.cfg.Pace.Again, func() {
			if a.ends.Err() == nil {
				a.readMounts()
			}
		})
	}
}
