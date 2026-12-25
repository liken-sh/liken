// Package watchdir runs a function when a file of a directory changes.
package watchdir

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// Explain names the limit of the kernel that an error of inotify is about. For too many
// watches the kernel says that no space is left on the device, and that must not look
// like a full disk, so the error does not wrap it.
func Explain(err error) error {
	switch {
	case errors.Is(err, unix.ENOSPC):
		return errors.New("the user of this process has as many inotify watches as fs.inotify.max_user_watches of the node allows")
	case errors.Is(err, unix.EMFILE):
		return fmt.Errorf("the process has as many open files as its limit allows, or its user as many inotify instances as fs.inotify.max_user_instances of the node allows: %w", err)
	}
	return err
}

// Run calls load after the watch exists, and again after each change, until
// ctx ends. It watches the directory and not its files, because the kubelet
// and the plugin replace a file by a rename. When the kernel dropped events,
// it calls load too.
func Run(ctx context.Context, dir string, load func()) error {
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return Explain(err)
	}
	file := os.NewFile(uintptr(fd), dir)
	defer file.Close()
	_, err = unix.InotifyAddWatch(fd, dir, unix.IN_MOVED_TO|unix.IN_MOVED_FROM|unix.IN_CREATE|unix.IN_CLOSE_WRITE|unix.IN_DELETE|unix.IN_MOVE_SELF)
	if err != nil {
		return fmt.Errorf("watching %s: %w", dir, Explain(err))
	}
	stop := context.AfterFunc(ctx, func() { file.Close() })
	defer stop()
	load()
	var buffer [8192]byte
	for {
		n, err := file.Read(buffer[:])
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading file events in %s: %w", dir, err)
		}
		for b := buffer[:n]; len(b) >= unix.SizeofInotifyEvent; {
			mask := binary.NativeEndian.Uint32(b[4:])
			if mask&(unix.IN_IGNORED|unix.IN_MOVE_SELF) != 0 {
				return fmt.Errorf("lost the watch on %s", dir)
			}
			size := binary.NativeEndian.Uint32(b[12:])
			b = b[unix.SizeofInotifyEvent:]
			if size > uint32(len(b)) {
				return fmt.Errorf("incomplete inotify event in %s", dir)
			}
			b = b[size:]
		}
		load()
	}
}
