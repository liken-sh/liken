package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestUnsafePath(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, *csiWorld)
	}{
		{"outside pods", func(t *testing.T, w *csiWorld) { w.req.TargetPath = t.TempDir() + "/mount" }},
		{"traversal", func(t *testing.T, w *csiWorld) { w.req.TargetPath += "/../mount" }},
		{"source alias", func(t *testing.T, w *csiWorld) { w.agent.answer.Directory = t.TempDir() }},
		{"crafted UID", func(t *testing.T, w *csiWorld) { w.agent.answer.DatabaseUID = "../copies/db-1" }},
		{"source link", func(t *testing.T, w *csiWorld) {
			dir := w.agent.answer.Directory
			check(t, os.Rename(dir, dir+"2"))
			check(t, os.Symlink(dir+"2", dir))
		}},
		{"file link", func(t *testing.T, w *csiWorld) {
			path := w.agent.answer.Directory + "/database.sqlite"
			check(t, os.Rename(path, path+"2"))
			check(t, os.Symlink(path+"2", path))
		}},
		{"target link", func(t *testing.T, w *csiWorld) { check(t, os.Symlink(t.TempDir(), w.req.TargetPath)) }},
		{"parent link", func(t *testing.T, w *csiWorld) {
			dir := filepath.Dir(w.req.TargetPath)
			check(t, os.Remove(dir))
			check(t, os.Symlink(t.TempDir(), dir))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := startPlugin(t, http.NotFoundHandler())
			tc.prepare(t, w)
			equal(t, w.publish(t.Context()) != nil, true)
			equal(t, w.table.binds, 0)
		})
	}
}

func TestFailedBindCanBeRetried(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	w.table.bindErr = unix.EPERM
	equal(t, w.publish(t.Context()) != nil, true)
	equal(t, len(w.table.entries), 0)
	w.table.bindErr = nil
	check(t, w.publish(t.Context()))
	equal(t, w.table.binds, 1)
}

func TestKernelIdentifiesAMountRoot(t *testing.T) {
	root, err := directory("/")
	check(t, err)
	defer root.Close()
	mount, err := kernel{}.inspect(root)
	check(t, err)
	source, err := identityOf(root)
	check(t, err)
	equal(t, mount.Source, source)
	plain, err := directory(t.TempDir())
	check(t, err)
	defer plain.Close()
	b, err := kernel{}.inspect(plain)
	check(t, err)
	equal(t, b, binding{})
}

func TestUnpublishRejectsLinks(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	check(t, w.publish(t.Context()))
	target := w.req.TargetPath
	check(t, os.Remove(target))
	check(t, os.Symlink(w.agent.answer.Directory, target))
	equal(t, w.leave(t.Context()) != nil, true)
	equal(t, len(w.table.entries), 1)
}

func TestChangingAnExistingVolumeIsAConflict(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	w.req.Readonly = true
	check(t, w.publish(t.Context()))
	w.req.Readonly = false
	equal(t, status.Code(w.publish(t.Context())), codes.AlreadyExists)
	equal(t, w.table.binds, 1)
}

func TestRepairAChangedMountFlag(t *testing.T) {
	w := startPlugin(t, http.NotFoundHandler())
	w.req.Readonly = true
	check(t, w.publish(t.Context()))
	expected := w.table.entries[w.req.TargetPath]
	damaged := expected
	damaged.Flags &^= unix.MOUNT_ATTR_RDONLY
	w.table.entries[w.req.TargetPath] = damaged
	check(t, w.publish(t.Context()))
	equal(t, w.table.entries[w.req.TargetPath], expected)
}
