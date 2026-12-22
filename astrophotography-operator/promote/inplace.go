package promote

// An archive.path can lead to the outbox directory that already holds
// the frame, on the outbox's own claim or on another mount of the same
// storage. The file at the frame's archived path is then the frame
// itself. Its hash matches, and deleting the outbox file would delete
// the only copy.

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// inPlace reports whether removing source could remove the archived
// file at target. It returns an error when either file is missing, so a
// caller never removes a frame that has no archived file.
//
// Two hard links to one file are not in place, because the file stays
// under the archived name. linkThenUnlink leaves such a pair when the
// pod is killed between its two steps. Both names end in the same file
// name, so they are one directory entry only when their directories are
// one directory.
func inPlace(source, target string) (bool, error) {
	// A symbolic link at target can lead to source.
	target, err := filepath.EvalSymlinks(target)
	if err != nil {
		return false, err
	}
	var files [4]fs.FileInfo
	for i, name := range []string{source, target, filepath.Dir(source), filepath.Dir(target)} {
		if files[i], err = os.Stat(name); err != nil {
			return false, err
		}
	}
	if os.SameFile(files[0], files[1]) {
		return os.SameFile(files[2], files[3]), nil
	}
	return oneFile(files[0], files[1]), nil
}

// oneFile reports whether two files on different devices look like one
// file. Two mounts of one network share can have different device
// numbers, and os.SameFile then says that a file on both is two files.
// The inode number comes from the server, so it is the same on both
// mounts, and so is the time of the last write. A copy that the Job made
// has a later time than its frame.
func oneFile(a, b fs.FileInfo) bool {
	x, okX := a.Sys().(*syscall.Stat_t)
	y, okY := b.Sys().(*syscall.Stat_t)
	return okX && okY && x.Ino == y.Ino && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
