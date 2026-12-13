package machine

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A symlink to itself appears in directory listings as a non-directory
// entry, so HashImageTarballs tries to open it. Even root gets ELOOP.
func unreadableFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating the directory of %s: %v", path, err)
	}
	if err := os.Symlink(filepath.Base(path), path); err != nil {
		t.Fatalf("creating a symlink loop at %s: %v", path, err)
	}
	return path
}

func wantSymlinkLoop(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, syscall.ELOOP) {
		t.Errorf("reading through a symlink loop returned %v, want ELOOP", err)
	}
}
