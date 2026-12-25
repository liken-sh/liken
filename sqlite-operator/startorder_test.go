package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/sqlite-operator/mounts"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// After a power cut, store.Open has to be the first to use the file. It can tell the commits
// that the disk lost from damage only while the rest of the log is as the power cut left it.
// A program that wrote first would go over the start of that rest.

// TestAMountWaitsForTheOpenFile has a disk that is slow for the agent after a power cut.
func TestAMountWaitsForTheOpenFile(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "a-keeper")
	a := w.nodes["a-keeper"]
	a.start().use().set("before", 1)
	a.program.kill()
	a.stop()
	a.boot = "boot-2"
	check(t, os.RemoveAll(a.path("run")))
	check(t, os.MkdirAll(a.path("run"), 0o700))
	w.pace.Mount = 300 * time.Millisecond

	reached, works := make(chan struct{}), make(chan struct{})
	reach, work := sync.OnceFunc(func() { close(reached) }), sync.OnceFunc(func() { close(works) })
	hookDisk(t, a.path("state"), func(op, path, _ string, _ int64) error {
		if strings.HasPrefix(filepath.Base(path), store.FileName) {
			reach()
			<-works
		}
		return nil
	})
	a.start()
	t.Cleanup(work) // before the stop of the agent, which would wait for it
	eventually(t, "the copy is still opening", func() bool { return a.refusedWith("progress", 0) == mounts.Unavailable })
	<-reached
	equal(t, a.refusedWith("progress", 0), mounts.Unavailable)
	work()
	a.use().sees("before", 1)
}

// TestNoMountBeforeTheAnswerOfTheAgent has a machine that lost its mounts at a boot.
func TestNoMountBeforeTheAnswerOfTheAgent(t *testing.T) {
	w := startPlugin(t, nodeAPI(false))
	check(t, w.publish(t.Context()))
	untouched := func() {
		t.Helper()
		equal(t, w.table.binds, 1) // from before the boot
		equal(t, len(w.table.entries), 0)
		equal(t, len(w.holds.targets), 0) // The plugin keeps the log of a mounted copy open.
	}
	clear(w.table.entries)
	w.restart(t)
	untouched()
	w.agent.mount = func(context.Context, mounts.MountRequest) error {
		untouched()
		return &mounts.Error{Reason: mounts.Unavailable, Message: "The copy is still opening"}
	}
	equal(t, w.publish(t.Context()) == nil, false)
	untouched()
	w.agent.mount = func(context.Context, mounts.MountRequest) error { untouched(); return nil }
	check(t, w.publish(t.Context()))
	equal(t, w.table.binds, 2)
}
