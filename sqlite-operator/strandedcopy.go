package main

import (
	"errors"
	"log/slog"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/kubernetes/events"
)

// A Database can be deleted, or deleted and made again, while a pod has its
// copy mounted. The mount follows the directory, so when the agent moved it to
// kept/, the pod would write to files that nobody serves and nobody shows. So
// the copy stays open in its place until the last unmount, and the pod gets an
// Event. The copy of the new Database has another UID and another directory.

const (
	databaseGone        = "DatabaseGone"
	databaseGoneMessage = "The Database of this copy was deleted, or deleted and made again. The edits of this pod reach no other node any more. Start the pod again to mount the copy of the present Database"
	podStranded         = "SQLiteDatabaseGone"
)

// podRef is a pod that has a copy, from the record of the plugin.
type podRef struct{ namespace, name, uid string }

// claim takes the files of a copy that no pod has, until they are moved. Every
// caller that takes a copy away asks here. A pod has the copy
//   - when the agent answered its mount a moment ago,
//   - when the plugin has a record of it, or one that the agent cannot read,
//   - or when the plugin holds the lock, which it takes for each record and for
//     each mount that the kernel lists at its start.
//
// The claim is a lock too, so a mount that comes meanwhile fails and is tried
// again. It needs the lock of the agent.
func (a *nodeAgent) claim(d *database) bool {
	for pod, at := range d.mountAsked {
		if time.Since(at) >= a.cfg.Pace.Asked {
			delete(d.mountAsked, pod) // It was given up, or its record is gone.
			d.hadPod = time.Now()
		}
	}
	if len(d.mountAsked) > 0 || a.mounted[d.uid] || a.unread != "" {
		return false
	}
	dir, err := identityAt(d.dir())
	if errors.Is(err, os.ErrNotExist) {
		return true // Nothing is there to take away.
	}
	var file *os.File
	if err == nil {
		file, err = lockCopy(a.cfg.StateDir, dir, exclusive)
	}
	if err != nil {
		if !errors.Is(err, unix.EAGAIN) {
			slog.Error("Locking a copy before it goes away", "databaseUID", d.uid, "error", err)
		}
		return false
	}
	d.claimed = file
	return true
}

// inUse reports whether a pod has the copy. It needs the lock of the agent.
func (a *nodeAgent) inUse(d *database) bool {
	if !a.claim(d) {
		return true
	}
	d.claimed.Close()
	d.claimed = nil
	return false
}

// strand keeps a copy whose Database is gone, because a pod has it. It needs the
// lock.
func (a *nodeAgent) strand(d *database) {
	if !d.gone {
		slog.Warn("The Database is gone, and its copy stays until no pod has it", "database", d.facts.Namespace+"/"+d.facts.Name, "databaseUID", d.uid)
		d.gone = true
		d.facts.Registered = false
		// The copy of a new Database with the name has the same labels.
		a.metrics.forget(d)
		d.names.Store(nil)
	}
	for _, pod := range a.pods[d.uid] {
		if !d.warned[pod.uid] {
			d.warned[pod.uid] = true
			a.recorder.Warning(events.ObjectReference{APIVersion: "v1", Kind: "Pod", Namespace: pod.namespace, Name: pod.name, UID: pod.uid}, podStranded, databaseGoneMessage)
		}
	}
}

// stranded reports whether a copy waits for its unmount. It needs the lock.
func (a *nodeAgent) stranded() bool {
	for _, d := range a.databases {
		if d.gone {
			return true
		}
	}
	return false
}

// hasMounted reports whether the plugin has a record of a mount of a directory.
func (a *nodeAgent) hasMounted(dir fileID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sources[dir]
}
