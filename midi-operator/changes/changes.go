// Package changes says when the files in some directories change. The kernel
// reports it (inotify), so nothing reads them on a timer.
package changes

import (
	"fmt"
	"os"
	"syscall"
)

// A write counts when its file is closed. IN_ATTRIB is a chmod, which can let the
// program read a file. The kubelet replaces the files of a
// ConfigMap by renaming a link in their directory.
const mask = syscall.IN_CLOSE_WRITE | syscall.IN_CREATE | syscall.IN_MOVED_TO | syscall.IN_MOVED_FROM |
	syscall.IN_ATTRIB | syscall.IN_DELETE | syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF

// A Watch reports changes in the directories that were added to it.
type Watch struct {
	descriptor int
	file       *os.File
	// changed holds one change at most, so a burst is one.
	changed chan struct{}
	ended   chan struct{}
}

// Start starts a watch of no directory.
func Start() (*Watch, error) {
	descriptor, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("opening an inotify instance: %w", err)
	}
	// The descriptor doesn't block, so Close ends a read that waits.
	w := &Watch{descriptor: descriptor, file: os.NewFile(uintptr(descriptor), "inotify"), changed: make(chan struct{}, 1), ended: make(chan struct{})}
	go w.read()
	return w, nil
}

// Add watches a directory, and not the ones in it. Adding one again does nothing.
// Add a directory before you read it, so that no change is lost between the two.
func (w *Watch) Add(directory string) error {
	if _, err := syscall.InotifyAddWatch(w.descriptor, directory, mask|syscall.IN_ONLYDIR); err != nil {
		return fmt.Errorf("watching %s: %w", directory, err)
	}
	return nil
}

// Changed gets a value after a change. One value can stand for many changes, and one
// that was lost in the kernel's queue brings a value too. So read everything again.
func (w *Watch) Changed() <-chan struct{} { return w.changed }

// Close ends the watch.
func (w *Watch) Close() {
	w.file.Close()
	<-w.ended
}

func (w *Watch) read() {
	defer close(w.ended)
	events := make([]byte, 4096)
	for {
		if _, err := w.file.Read(events); err != nil {
			return
		}
		select {
		case w.changed <- struct{}{}:
		default:
		}
	}
}
