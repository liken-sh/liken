package main

// removal.go takes a volume's directory out of the store in two steps:
// a rename out of volumes/, and then the deletion of its files. A
// deletion can stop partway, when the driver is killed or when one file
// cannot be deleted. If it ran in place, the next stage of the handle
// would find a work tree with files missing, take them for files that a
// pod deleted, and push that.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// removedPrefix starts the name of a removed volume's directory. The
// directory is beside volumes/ and not in it, because any prefix can
// also start a git volume's handle.
const removedPrefix = "removed-"

// takeOut renames the volume's directory and returns its new path. The
// name has a hash of the handle, because the longest handle leaves no
// room for a prefix in a file name. The number after it goes up when an
// earlier removal of the same handle still has files, so those files
// cannot stop this removal.
func (s *store) takeOut(id string) (string, error) {
	sum := sha256.Sum256([]byte(id))
	name := removedPrefix + hex.EncodeToString(sum[:16]) + "."
	for number := 0; ; number++ {
		removed := filepath.Join(s.root, name+strconv.Itoa(number))
		err := os.Rename(s.volumeDir(id), removed)
		if !errors.Is(err, fs.ErrExist) {
			return removed, err
		}
	}
}

// deleteRemovals deletes the files that an earlier removal left. It runs
// when the driver starts and at each periodic sweep.
func (n *node) deleteRemovals(ctx context.Context) {
	entries, err := os.ReadDir(n.store.root)
	if err != nil && !absent(err) {
		n.logger.WarnContext(ctx, "The store was not read for the files of earlier removals", "error", err)
		return
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), removedPrefix) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(n.store.root, entry.Name())); err != nil {
			n.logger.WarnContext(ctx, "The files of an earlier removal were not deleted, and the next sweep retries",
				"directory", entry.Name(), "error", err)
		}
	}
}
