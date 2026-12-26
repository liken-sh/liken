package main

import (
	"errors"
	"fmt"
	"sync"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// A Database can ask for pages of another size. SQLite cannot change those of a file that
// a program has open, so the agent opens the copy again when its last pod is gone, and Open
// replaces the file then. After a reboot, no pod has it either.

// errOldPages ends the loop of a copy whose file can get pages of another size now.
var errOldPages = errors.New("no pod has the file, so its pages can get another size")

// pages is what the last Open found.
type pages struct {
	have int
	// tried is the size that the last Open without a pod asked for. When the file did not
	// get it, the next try comes after the next pod, or when the copy opens again for
	// another reason.
	tried int
}

// ownLock is the lock of withoutPods. heldByPlugin must not take it for one of the plugin.
type ownLock struct {
	mu   sync.Mutex
	held bool
}

// withoutPods takes the lock on the copy until end, when its file has pages of another size
// than want and no pod can have it mounted. The plugin has no lock for a moment when it
// starts, so its records count too.
func (d *database) withoutPods(want int) (alone bool, end func()) {
	end = func() {}
	dir, err := identityAt(d.dir())
	if err != nil || want == 0 || store.PageSizeOf(d.dir()) == want {
		return false, end // A new file gets the right size anyway.
	}
	now, _, _ := d.lastPod()
	d.agent.mu.Lock()
	if d.pages.tried = want; now {
		d.pages.tried = 0
	}
	d.agent.mu.Unlock()
	if now {
		return false, end
	}
	d.own.mu.Lock()
	defer d.own.mu.Unlock()
	lock, err := lockCopy(d.agent.cfg.StateDir, dir, exclusive)
	if err != nil {
		d.log.Warn("Could not lock the copy to change the size of its pages", "error", err)
		return false, end
	}
	d.own.held = true
	return true, func() {
		d.own.mu.Lock()
		defer d.own.mu.Unlock()
		lock.Close()
		d.own.held = false
	}
}

// sawPages tells what an Open did about the size.
func (d *database) sawPages(st *store.Store) {
	have, failed := st.PageSize(), st.OldPages()
	d.agent.mu.Lock()
	d.pages.have = have
	d.agent.mu.Unlock()
	d.board.update(func(s *shown) { s.pageSize = have })
	switch {
	case st.Converted():
		d.note("PageSizeChanged", fmt.Sprintf("The file has pages of %d bytes now", have))
	case failed != nil:
		d.warn("PageSizeNotChanged", "The copy works with the pages that it has. The agent tries again after the next pod that mounts the copy: "+firstLetters(failed.Error(), 500))
	}
}

// convertWithoutPods opens the copy again when that can change the size of its pages. Only
// the goroutine that writes the DatabaseCopy uses it.
func (d *database) convertWithoutPods() {
	d.agent.mu.Lock()
	want, p := d.facts.PageSize, d.pages
	d.agent.mu.Unlock()
	if want == 0 || p.have == 0 || p.have == want {
		return
	}
	switch now, hidden, _ := d.lastPod(); {
	case hidden:
		// Nothing announces the end of the lock.
		d.look = again(d.look, d.agent.cfg.Pace.Again, func() { nudge(d.publish) })
		fallthrough
	case now:
		d.agent.mu.Lock()
		d.pages.tried = 0
		d.agent.mu.Unlock()
	case p.tried != want:
		d.box.do(func(l *live) error {
			if now, _, _ := l.d.lastPod(); now {
				return nil
			}
			return errOldPages
		})
	}
}
