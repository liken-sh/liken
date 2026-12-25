package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	sqlite "github.com/ncruces/go-sqlite3"
)

func openWAL(dir string) (*sqlite.Conn, error) {
	path := filepath.Join(dir, "database.sqlite")
	// The agent must already have prepared the sidecars with pod permissions.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Lstat(path + suffix)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%q must be a regular file", path+suffix)
		}
	}
	db, err := sqlite.OpenFlags(path, sqlite.OPEN_READWRITE|sqlite.OPEN_NOFOLLOW)
	if err != nil {
		return nil, err
	}
	// This can be the last connection that closes. SQLite would then move the log into the
	// database and delete it, and with a damaged file that loses edits.
	_, checkpoint := db.Config(sqlite.DBCONFIG_NO_CKPT_ON_CLOSE, true)
	_, log := db.FileControl("main", sqlite.FCNTL_PERSIST_WAL, true)
	if err = errors.Join(checkpoint, log); err == nil {
		// A program can have a lock for a moment.
		err = db.BusyTimeout(250 * time.Millisecond)
	}
	if err == nil {
		// SQLite opens the log lazily. Finish the statement so the connection
		// keeps the log open without retaining a snapshot across checkpoints.
		err = db.Exec("PRAGMA schema_version")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// hold keeps a mounted copy. The lock says to the agent that a pod has it.
type hold struct {
	count int // under the mutex of holds
	id    fileID

	mu   sync.Mutex   // held while the files open, which can take long
	db   *sqlite.Conn // nil when only the lock is needed
	lock *os.File
}

func (h *hold) open(state, dir string, log bool) (err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lock == nil {
		if h.lock, err = lockCopy(state, h.id, shared); err != nil {
			return fmt.Errorf("locking the copy, which the agent can be moving away: %w", err)
		}
	}
	if log && h.db == nil {
		h.db, err = openWAL(dir)
	}
	return err
}

func (h *hold) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.db != nil {
		h.db.Close()
	}
	if h.lock != nil {
		h.lock.Close()
	}
	h.db, h.lock = nil, nil
}

// Each copy needs just one idle connection even on a node with many pods. The
// mutex is never held during work on a disk, so one slow copy does not hold up
// the mounts of the others.
type holds struct {
	state   string // the directory with the locks
	mu      sync.Mutex
	copies  map[fileID]*hold
	targets map[string]fileID
}

func (h *holds) acquire(path string, id fileID, dir string) error {
	return h.take(path, id, dir, true)
}

// guard locks a mounted copy that nothing holds, without opening it.
func (h *holds) guard(path string, id fileID) error {
	return h.take(path, id, "", false)
}

// take keeps a target that was there when the log does not open, because its lock
// still says that the copy is mounted.
func (h *holds) take(path string, id fileID, dir string, log bool) error {
	held, added := h.of(path, id)
	err := held.open(h.state, dir, log)
	if err != nil && added {
		h.drop(path)
	}
	return err
}

// of counts the target for the copy that it has mounted, and reports whether the
// target is a new one.
func (h *holds) of(path string, id fileID) (held *hold, added bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.copies == nil {
		h.copies = make(map[fileID]*hold)
		h.targets = make(map[string]fileID)
	}
	held = h.copies[id]
	if held == nil {
		held = &hold{id: id}
		h.copies[id] = held
	}
	if had, known := h.targets[path]; !known || had != id {
		h.targets[path] = id
		held.count++
		added = true
	}
	return held, added
}

func (h *holds) drop(path string) {
	h.mu.Lock()
	id, known := h.targets[path]
	held := h.copies[id]
	last := false
	if known {
		delete(h.targets, path)
		held.count--
		if last = held.count == 0; last {
			delete(h.copies, id)
		}
	}
	h.mu.Unlock()
	if last {
		held.close()
	}
}

func (h *holds) close() {
	h.mu.Lock()
	copies := h.copies
	h.copies, h.targets = nil, nil
	h.mu.Unlock()
	for _, held := range copies {
		held.close()
	}
}
