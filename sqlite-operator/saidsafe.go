package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// A person erases a disk because its DatabaseCopy says SafeToRemove. When the
// machine is dead by then, nobody corrects the object. So it must be false before
// the copy can get an edit that no other node has, and only a pod that mounts the
// copy writes one.
//
//   - The agent notes on the disk that the object can say True, and only then
//     writes that.
//   - A mount leaves its mark first and then reads the note. When the object can say
//     True, the mount waits until the API server has the False.
//   - The report writes no True while a mount has its mark, and looks at the marks
//     after the note is on the disk. So one of the two always sees the other.
//   - A True needs a count that began after the last pod. See podsofacopy.go.

// saidSafe is the note.
type saidSafe struct {
	// Said is whether the object can say True. A write whose answer did not come
	// counts too.
	Said bool `json:"said"`
	// Asked has the mounts that the agent answered, by the UID of the pod. The record
	// of a mount comes after the answer, and the agent can end between the two.
	Asked map[string]time.Time `json:"asked,omitempty"`
}

type safetyNote struct {
	mu sync.Mutex
	saidSafe
	takeBack chan chan error // to the goroutine that writes the DatabaseCopy
}

func (s state) saidSafeFile(u uid) string { return filepath.Join(s.saved(), u.String()+".said-safe") }

// readSaidSafe takes a note that it cannot read as a True.
func (s state) readSaidSafe(u uid) (n saidSafe) {
	data, err := os.ReadFile(s.saidSafeFile(u))
	if errors.Is(err, fs.ErrNotExist) {
		return saidSafe{}
	}
	if err != nil || json.Unmarshal(data, &n) != nil {
		return saidSafe{Said: true}
	}
	return n
}

// forget removes what the agent saved about a copy that is gone.
func (s state) forget(u uid) error {
	var failed error
	for _, name := range []string{s.savedFile(u), s.saidSafeFile(u), s.cutCheckFile(u), s.unsealedFile(u)} {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

func (d *database) changeSaidSafe(change func(*saidSafe)) error {
	d.safety.mu.Lock()
	defer d.safety.mu.Unlock()
	next := d.safety.saidSafe
	next.Asked = maps.Clone(next.Asked)
	change(&next)
	if next.Said == d.safety.Said && maps.EqualFunc(next.Asked, d.safety.Asked, time.Time.Equal) {
		return nil
	}
	data, err := json.Marshal(next)
	if err == nil {
		err = replaceFile(d.agent.state.saidSafeFile(d.uid), data)
	}
	if err != nil {
		return fmt.Errorf("saving what the DatabaseCopy says: %w", err)
	}
	d.safety.saidSafe = next
	return nil
}

// noteMount runs before the agent answers a mount. An error costs little: the note
// only counts when the agent ends before the plugin has its record.
func (d *database) noteMount(pod string, at time.Time) {
	if err := d.changeSaidSafe(func(n *saidSafe) {
		maps.DeleteFunc(n.Asked, func(_ string, asked time.Time) bool { return time.Since(asked) >= d.agent.cfg.Pace.Asked })
		if n.Asked == nil {
			n.Asked = map[string]time.Time{}
		}
		n.Asked[pod] = at.UTC()
	}); err != nil {
		d.log.Warn("Could not note a mount", "error", err)
	}
	// A mount that the plugin gave up has no record, and its end no event.
	time.AfterFunc(d.agent.cfg.Pace.Asked, func() { nudge(d.publish) })
}

// forgetMounts drops the marks of the mounts that have a record now, or that failed.
func (d *database) forgetMounts() {
	if err := d.changeSaidSafe(func(n *saidSafe) {
		d.agent.mu.Lock()
		defer d.agent.mu.Unlock()
		maps.DeleteFunc(n.Asked, func(pod string, _ time.Time) bool { return d.mountAsked[pod].IsZero() })
	}); err != nil {
		d.log.Warn("Could not forget a mount", "error", err)
	}
}

// canSaySafe is whether the DatabaseCopy can say SafeToRemove. The watch knows it too
// when the note is gone, or when an older agent wrote the object.
func (d *database) canSaySafe() bool {
	d.safety.mu.Lock()
	said := d.safety.Said
	d.safety.mu.Unlock()
	f := d.current()
	unknown := !f.Registered && !d.agent.cluster.read.copies.Load()
	return said || unknown || saysSafe(d.object(f))
}

func saysSafe(o *sqlite.DatabaseCopy) bool {
	return o != nil && slices.ContainsFunc(o.Status.Conditions, func(c sqlite.Condition) bool {
		return c.Type == sqlite.SafeToRemove && c.Status == conditions.True
	})
}

// maySaySafe runs before a write with True, and says whether the count still proves it.
func (d *database) maySaySafe(s *shown) bool {
	if err := d.changeSaidSafe(func(n *saidSafe) { n.Said = true }); err != nil {
		d.log.Error("The DatabaseCopy does not say SafeToRemove, because the agent cannot note it", "error", err)
		s.safe = false
		return false
	}
	d.checkSafe(s)
	return s.safe
}

// notSafeAnyMore returns when the DatabaseCopy does not say SafeToRemove, whatever
// happens to this machine after that. The mark of the mount is there before.
func (d *database) notSafeAnyMore(ctx context.Context) error {
	if !d.canSaySafe() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, d.agent.cfg.Pace.Mount)
	defer cancel()
	done := make(chan error, 1)
	err := error(nil)
	select {
	case d.safety.takeBack <- done:
		select {
		case err = <-done:
		case <-ctx.Done():
			err = ctx.Err()
		}
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		return refusal(mounts.StillSafeToRemove, "The DatabaseCopy of this node can still say that the disk of the copy is safe to erase. A pod can write only after the API server has the correction: "+err.Error())
	}
	return nil
}

// writeNotSafe runs in the goroutine that writes the DatabaseCopy, so no True of this
// agent comes after it. A True whose answer never came can still be on its way. It
// has the old version of the object, and the API server refuses it after this write.
// That needs a write that changes something, so the time of the condition moves too.
func (d *database) writeNotSafe() error {
	c, f := d.agent.cluster, d.current()
	if !c.copies.View.Ready() {
		return errors.New("the agent does not see the API server")
	}
	held := d.object(f)
	if held == nil {
		// A new object says nothing yet, and a late write is about the old one.
		return d.unsaid()
	}
	uid := held.UID
	next := sqlite.Condition{Type: sqlite.SafeToRemove, Status: conditions.False, Reason: sqlite.Mounted, Message: mountedMessage}
	wrote, err := informer.SettleStatus[sqlite.DatabaseCopy](d.agent.cfg.Client, c.copies.Versions, copiesPath(f.Namespace)+"/"+held.Name, held, func(o *sqlite.DatabaseCopy) bool {
		if o.UID != uid {
			return false
		}
		o.APIVersion, o.Kind = sqlite.APIVersion, "DatabaseCopy"
		next.ObservedGeneration = o.Generation
		next.LastTransitionTime = time.Now().UTC().Truncate(time.Second)
		list := slices.DeleteFunc(slices.Clone(o.Status.Conditions), func(c sqlite.Condition) bool {
			if c.Type == sqlite.SafeToRemove && !next.LastTransitionTime.After(c.LastTransitionTime) {
				next.LastTransitionTime = c.LastTransitionTime.Add(time.Second)
			}
			return c.Type == sqlite.SafeToRemove
		})
		o.Status.Conditions = append(list, next)
		return true
	})
	if err == nil && !wrote {
		err = errors.New("another DatabaseCopy has the name now")
	}
	if err != nil {
		return err
	}
	d.agent.recorder.Transition(d.reference(f), next, "")
	return d.unsaid()
}

// unsaid is for after the correction. When the disk does not take the note, the next
// mount only corrects the object once more.
func (d *database) unsaid() error {
	if err := d.changeSaidSafe(func(n *saidSafe) { n.Said = false }); err != nil {
		d.log.Warn("Could not note that the DatabaseCopy does not say SafeToRemove", "error", err)
	}
	return nil
}
