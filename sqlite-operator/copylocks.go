package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// A mounted directory is the volume of a pod, and a program there can lock it,
// as "flock /data" does. So the lock on a copy is in a file that no pod sees.
// Each directory of a copy has one byte of it, at a place that comes from its
// inode. So the lock follows the directory to kept/, and an older copy of the same
// Database has another one. The file is empty and is never deleted, so nobody can
// lock a file that just went away. Two directories with the same byte would only
// wait for each other.
const copyLocks = "copies.lock"

const (
	shared    = unix.F_RDLCK // what the plugin has for each mounted copy
	exclusive = unix.F_WRLCK // what the agent takes before it moves or removes a copy
)

func lockOf(dir fileID, how int16) unix.Flock_t {
	key := binary.BigEndian.AppendUint64(nil, dir.Device)
	sum := sha256.Sum256(binary.BigEndian.AppendUint64(key, dir.Inode))
	return unix.Flock_t{Type: how, Whence: io.SeekStart, Start: int64(binary.BigEndian.Uint64(sum[:]) >> 2), Len: 1}
}

// lockCopy locks the directory of a copy without waiting, until the file is
// closed or the process ends. The error is EAGAIN when another one has it.
func lockCopy(stateDir string, dir fileID, how int16) (*os.File, error) {
	name := filepath.Join(stateDir, copyLocks)
	file, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o600)
	if errors.Is(err, unix.EROFS) && how == shared {
		file, err = os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	}
	if err != nil {
		return nil, err
	}
	// The lock belongs to this open file and not to the process, so each call
	// has one of its own.
	lock := lockOf(dir, how)
	if err := unix.FcntlFlock(file.Fd(), unix.F_OFD_SETLK, &lock); err != nil {
		return nil, errors.Join(&os.PathError{Op: fmt.Sprintf("lock the directory %d in", dir.Inode), Path: name, Err: err}, file.Close())
	}
	return file, nil
}
