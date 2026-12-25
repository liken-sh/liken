package store

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// The kernel allows a user only so many inotify instances, often 128, and the
// kubelet and containerd need some of them. So all copies share one. It exists
// while at least one copy has a watch.
var shared inotify

type inotify struct {
	mu   sync.Mutex
	file *os.File
	raw  int
	// Two stores on one directory get the same number from the kernel.
	users map[int32]map[*logWatch]bool
	count int
}

// logWatch is the watch of one copy: its directory, and its log.
type logWatch struct {
	path     string
	dir, log int32
	events   chan logEvent // room for one, and shared.mu guards the sends
	closed   bool
}

const (
	dirEvents = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_ONLYDIR
	logEvents = unix.IN_MODIFY | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_DONT_FOLLOW
)

func newLogWatch(path string) (*logWatch, error) {
	n := &shared
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.file == nil {
		fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
		if err != nil {
			return nil, err
		}
		n.file, n.raw, n.users = os.NewFile(uintptr(fd), "inotify"), fd, map[int32]map[*logWatch]bool{}
		go n.read(n.file)
	}
	n.count++
	w := &logWatch{path: path, dir: -1, log: -1, events: make(chan logEvent, 1)}
	err := n.add(w, &w.dir, filepath.Dir(path), dirEvents)
	if err == nil {
		err = n.add(w, &w.log, path, logEvents)
	}
	if err != nil {
		n.remove(w)
		return nil, err
	}
	return w, nil
}

// add needs the lock. No event of the new watch is read before users has it.
func (n *inotify) add(w *logWatch, number *int32, path string, mask uint32) error {
	wd, err := unix.InotifyAddWatch(n.raw, path, mask)
	if err != nil {
		return err
	}
	n.drop(w, *number)
	*number = int32(wd)
	if n.users[*number] == nil {
		n.users[*number] = map[*logWatch]bool{}
	}
	n.users[*number][w] = true
	return nil
}

func (n *inotify) drop(w *logWatch, number int32) {
	if !n.users[number][w] {
		return
	}
	delete(n.users[number], w)
	if len(n.users[number]) == 0 {
		delete(n.users, number)
		unix.InotifyRmWatch(n.raw, uint32(number)) // It fails when the file is gone.
	}
}

func (n *inotify) remove(w *logWatch) {
	if w.closed {
		return
	}
	w.closed = true
	n.drop(w, w.dir)
	n.drop(w, w.log)
	close(w.events)
	if n.count--; n.count == 0 && n.file != nil {
		n.file.Close() // It ends read.
		n.file = nil
	}
}

func (w *logWatch) close() {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	shared.remove(w)
}

func (n *inotify) read(file *os.File) {
	buffer := make([]byte, 64<<10)
	for {
		size, err := file.Read(buffer)
		n.mu.Lock()
		if n.file != file { // The last watch closed, and perhaps a new one began.
			n.mu.Unlock()
			return
		}
		if err != nil {
			// Nobody hears of a commit any more, so every copy opens again.
			for _, w := range n.all() {
				w.send(logEvent{lost: true, gone: true})
			}
			// The next watch makes a new instance. The old watches are not in it.
			n.file.Close()
			n.file = nil
			n.mu.Unlock()
			return
		}
		n.dispatch(buffer[:size])
		n.mu.Unlock()
	}
}

func (n *inotify) all() []*logWatch {
	seen := map[*logWatch]bool{}
	var all []*logWatch
	for _, users := range n.users {
		for w := range users {
			if !seen[w] {
				seen[w], all = true, append(all, w)
			}
		}
	}
	return all
}

// dispatch reads struct inotify_event records: the watch, the mask, a cookie,
// the length of the name, and the name with zeros after it. It joins the events
// of a batch, so a large commit wakes its copy once.
func (n *inotify) dispatch(b []byte) {
	found := map[*logWatch]logEvent{}
	for len(b) >= unix.SizeofInotifyEvent {
		number := int32(binary.NativeEndian.Uint32(b))
		mask := binary.NativeEndian.Uint32(b[4:])
		size := unix.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(b[12:]))
		name := unix.ByteSliceToString(b[unix.SizeofInotifyEvent:size])
		b = b[size:]
		if mask&unix.IN_Q_OVERFLOW != 0 { // The queue is shared, so each copy lost events.
			for _, w := range n.all() {
				found[w] = found[w].merge(logEvent{lost: true})
			}
			continue
		}
		if mask&unix.IN_IGNORED != 0 {
			continue // The kernel removed the watch of a deleted file.
		}
		for w := range n.users[number] {
			if event, relevant := n.event(w, number, mask, name); relevant {
				found[w] = found[w].merge(event)
			}
		}
	}
	for w, event := range found {
		w.send(event)
	}
}

func (n *inotify) event(w *logWatch, number int32, mask uint32, name string) (event logEvent, relevant bool) {
	switch {
	case number == w.log:
		return logEvent{gone: mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0}, true
	case name != filepath.Base(w.path):
		return logEvent{}, false
	}
	event.gone = true
	if mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0 {
		// The new log has the commits of new programs. When it is gone already,
		// its own event follows.
		if err := n.add(w, &w.log, w.path, logEvents); err != nil && !errors.Is(err, fs.ErrNotExist) {
			event.lost = true
		}
	}
	return event, true
}

// send needs the lock, so only one sender puts an event into the free place.
func (w *logWatch) send(event logEvent) {
	select {
	case waiting := <-w.events:
		event = waiting.merge(event)
	default:
	}
	w.events <- event
}
