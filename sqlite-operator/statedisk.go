package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/store"
)

// memoryFileSystems lose their files at a reboot. An overlay is refused
// whatever its upper layer is, because the upper layer cannot be read from
// inside a container.
var memoryFileSystems = map[int64]string{
	unix.TMPFS_MAGIC:           "tmpfs",
	unix.RAMFS_MAGIC:           "ramfs",
	unix.OVERLAYFS_SUPER_MAGIC: "overlay",
}

// checkDisk refuses a state directory that a reboot empties. A durable answer
// would be false there.
func checkDisk(dir string) error {
	var stat unix.Statfs_t
	if err := unix.Statfs(dir, &stat); err != nil {
		return fmt.Errorf("reading the file system of %s: %w", dir, err)
	}
	if name := memoryFileSystems[int64(stat.Type)]; name != "" {
		return fmt.Errorf("%s is on %s, and a reboot would erase every copy: patch the hostPath of the volume \"state\" to a directory on a disk", dir, name)
	}
	return nil
}

// lockState makes this the only agent, or the only plugin, on the state
// directory. The earlier one can still run, during a rollout or when its pod was
// deleted by force, so it waits for its end.
func lockState(ctx context.Context, dir, who string) (release func(), err error) {
	name := filepath.Join(dir, who+".lock")
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	if errors.Is(err, unix.EROFS) {
		f, err = os.Open(name) // It is enough for a lock, and somebody has to report the disk.
	}
	if err != nil {
		return nil, fmt.Errorf("opening the lock of the state directory: %w", err)
	}
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil {
		return func() { f.Close() }, nil
	}
	slog.Info("Waiting for the earlier process on this node to end", "process", who, "directory", dir)
	locked := make(chan error, 1)
	// Nothing can interrupt flock, so the goroutine outlives a canceled wait
	// and gives the lock back when it gets it.
	go func() {
		for {
			if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != unix.EINTR {
				locked <- err
				return
			}
		}
	}()
	select {
	case err := <-locked:
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("locking the state directory: %w", err)
		}
		return func() { f.Close() }, nil
	case <-ctx.Done():
		go func() { <-locked; f.Close() }()
		return nil, ctx.Err()
	}
}

// isFull reports whether an error means that the disk has no more room.
func isFull(err error) bool {
	return errors.Is(err, sqlite3.FULL) || errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT)
}

// isFull also knows the errors that SQLite gives without their cause: when it cannot
// make its index of the log larger, that is an error of the disk for it.
func (s *space) isFull(err error) bool {
	if isFull(err) || !isDiskError(err) || errors.Is(err, unix.EROFS) {
		return isFull(err)
	}
	free, failed := s.free(s.dir)
	return failed == nil && free < noSpace
}

// space keeps the reserve file, and gives it up when the disk is full.
type space struct {
	dir     string
	reserve store.Reserve
	free    func(string) (int64, error)
	changed func() // runs when the reserve was released or made again

	mu       sync.Mutex
	needs    map[chan struct{}]int64 // the room that damaged files need
	released bool
	little   bool // what short said last
}

const (
	// spaceEvery is how often the free space is read. A program that fills
	// the disk only gets an error in its own statement, and the kernel has no
	// event for it, so nothing else tells the agent.
	spaceEvery = 10 * time.Second
	// noSpace is so little that the next commits can fail.
	noSpace = 4 << 20
)

func (s *space) run(ctx context.Context) {
	tick := time.NewTicker(spaceEvery)
	defer tick.Stop()
	for {
		s.look()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *space) look() {
	free, err := s.free(s.dir)
	if err != nil {
		slog.Error("Reading the free space", "error", err)
		return
	}
	s.mu.Lock()
	released := s.released
	for room, size := range s.needs {
		if free+s.held() >= size {
			nudge(room)
			delete(s.needs, room)
		}
	}
	s.mu.Unlock()
	switch {
	case !released && free < noSpace:
		s.release()
	case released && free >= 2*s.reserve.Size:
		s.keep()
	}
	little := s.short()
	s.mu.Lock()
	changed := s.little != little
	s.little = little
	s.mu.Unlock()
	if changed {
		s.changed()
	}
}

// keep makes the reserve. A disk that has no room for it counts as full. Another
// error says nothing about the room.
func (s *space) keep() {
	err := s.reserve.Keep()
	if err != nil {
		slog.Error("Keeping free space in reserve", "error", err)
	}
	if err == nil || isFull(err) {
		s.set(err != nil)
	}
}

// held is what the reserve would give. The caller has the lock.
func (s *space) held() int64 {
	if s.released {
		return 0
	}
	return s.reserve.Size
}

// makeRoom gives up the reserve when the disk then has the room, and otherwise says
// how many bytes the disk lacks. room gets a value when it has them.
func (s *space) makeRoom(size int64, room chan struct{}) (lacks int64) {
	free, err := s.free(s.dir)
	if err != nil {
		return 0 // The copy finds out.
	}
	s.mu.Lock()
	held := s.held()
	if lacks = max(0, size-free-held); lacks > 0 {
		if s.needs == nil {
			s.needs = map[chan struct{}]int64{}
		}
		s.needs[room] = size
	} else {
		delete(s.needs, room)
	}
	s.mu.Unlock()
	if lacks == 0 && free < size && held > 0 {
		s.release()
	}
	return lacks
}

func (s *space) release() {
	if err := s.reserve.Release(); err != nil {
		slog.Error("Releasing the reserved space", "error", err)
		return
	}
	s.set(true)
}

func (s *space) set(released bool) {
	s.mu.Lock()
	was := s.released
	s.released = released
	s.mu.Unlock()
	if was != released {
		slog.Warn("The reserve of the disk changed", "released", released)
		s.changed()
	}
}

// short reports whether the disk has no room for what nobody needs. The caller
// removes files then, so an error does not count as short.
func (s *space) short() bool {
	free, err := s.free(s.dir)
	return s.full() || err == nil && free < 2*s.reserve.Size
}

func (s *space) full() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.released
}
