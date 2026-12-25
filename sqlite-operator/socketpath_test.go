package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	apps "k8s.io/api/apps/v1"

	"github.com/liken-sh/liken/sqlite-operator/mounts"
)

// socketPath is how long the path of a Unix socket can be. The kernel takes
// 108 bytes, and the last one is a zero.
const socketPath = 107

// shortDir is a t.TempDir for sockets, whose path would be too long there.
func shortDir(t testing.TB) string {
	t.Helper()
	parent := os.TempDir()
	if len(parent) > 24 {
		parent = "/tmp"
	}
	dir, err := os.MkdirTemp(parent, "sqlite")
	check(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestALongTemporaryDirectoryGivesShortSockets(t *testing.T) {
	t.Setenv("TMPDIR", "/"+strings.Repeat("d", 90))
	path := filepath.Join(state(shortDir(t)+"/state").copyDir(mustUID(databaseUID)), notifySocket)
	equal(t, len(path) <= socketPath, true)
}

// TestTheSocketsOfTheNodeHaveShortPaths has the paths in production. A copy
// has the UID of its Database in its path, and never a namespace or a name.
func TestTheSocketsOfTheNodeHaveShortPaths(t *testing.T) {
	paths := []string{
		filepath.Join(state(stateDir).copyDir(mustUID(databaseUID)), notifySocket),
		filepath.Join(keeperMount, notifySocket), mounts.Socket, csiSocket,
		"/var/lib/kubelet/plugins_registry/sqlite.liken.sh-reg.sock",
	}
	for _, c := range manifest[apps.DaemonSet](t, "node").Spec.Template.Spec.Containers {
		for _, arg := range c.Args {
			if _, path, isPath := strings.Cut(arg, "--kubelet-registration-path="); isPath {
				paths = append(paths, path)
			}
		}
	}
	equal(t, len(paths), 6)
	for _, path := range paths {
		if len(path) > socketPath {
			t.Errorf("the path %s has %d bytes", path, len(path))
		}
	}
}
