package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"
	"k8s.io/apimachinery/pkg/util/validation"
)

type record struct {
	Target, Volume, Namespace, Database, UID string
	// Pod and PodUID are for an Event of the agent.
	Pod, PodUID       string
	Binding           binding
	DataBy, ReleaseBy time.Time
}

func (n *csiNode) records() string { return filepath.Join(n.state, "mounts") }

func (n *csiNode) filename(path string) string {
	return filepath.Join(n.records(), fmt.Sprintf("%x.json", sha256.Sum256([]byte(path))))
}

func (n *csiNode) save(r record) error {
	f, err := os.CreateTemp(n.records(), ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(r)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), n.filename(r.Target))
}

func (n *csiNode) read(path string) (record, error) {
	r, err := n.load(n.filename(path))
	if errors.Is(err, os.ErrNotExist) {
		return record{}, nil
	}
	return r, err
}

func (n *csiNode) load(name string) (record, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return record{}, err
	}
	defer f.Close()
	const maxRecord = 32 << 10
	data, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err != nil {
		return record{}, err
	}
	var r record
	if len(data) > maxRecord || json.Unmarshal(data, &r) != nil || n.podUID(r.Target) == "" || name != n.filename(r.Target) ||
		(r.UID != "" && (len(validation.IsDNS1123Label(r.UID)) > 0 || r.Binding.Source == (fileID{}))) {
		return record{}, fmt.Errorf("invalid mount record %q", name)
	}
	return r, nil
}

func (n *csiNode) reopen(r record) error {
	dir := n.copyDir(r.UID)
	source, err := directory(dir)
	if errors.Is(err, os.ErrNotExist) {
		// A deleted Database can have been renamed while a pod still uses it.
		dir = r.Target
	} else if err != nil {
		return err
	} else {
		defer source.Close()
		id, err := identityOf(source)
		if err != nil {
			return err
		}
		if id != r.Binding.Source {
			return errors.New("copy directory changed since publish")
		}
	}
	return n.holds.acquire(r.Target, r.Binding.Source, dir)
}

func (n *csiNode) restore() error {
	if err := os.MkdirAll(n.records(), 0700); err != nil {
		return err
	}
	dir, err := directory(n.records())
	if err != nil {
		return err
	}
	dir.Close()
	entries, err := os.Open(n.records())
	if err != nil {
		return err
	}
	defer entries.Close()
	defer n.adopt()
	for {
		batch, err := entries.ReadDir(64)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range batch {
			if !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			r, err := n.load(filepath.Join(n.records(), entry.Name()))
			if err != nil {
				slog.Error("Could not read a mount record", "error", err)
				continue
			}
			if r.UID == "" {
				// It only has the end of a wait for the data. Without the
				// directory of the volume, its pod is gone.
				if _, err := os.Lstat(filepath.Dir(r.Target)); errors.Is(err, os.ErrNotExist) {
					n.forget(r.Target)
				}
				continue
			}
			b, err := n.current(r.Target)
			if err == nil && b == (binding{}) && r.ReleaseBy.IsZero() {
				// The machine lost its mounts at a boot, or the plugin ended
				// before the mount. The kubelet unmounts nothing for a pod that
				// was deleted meanwhile. For any other one it mounts again.
				n.forget(r.Target)
				continue
			}
			if err == nil && b.Source == r.Binding.Source {
				if err = n.reopen(r); err != nil {
					go n.openLater(r.Target)
				}
			}
			if err != nil {
				slog.Log(n.ctx, levelOf(err, 0), "Could not reopen a mounted copy", "databaseUID", r.UID, "error", err)
			}
			// Keep detached records for an unpublish retry, even without a Pod.
			if b == (binding{}) && err == nil && !r.ReleaseBy.IsZero() {
				n.resume(r)
			}
		}
	}
}

// adopt locks the copies that the kernel has mounted and that no record names,
// as after a record that nobody can read. The agent does not move them then.
func (n *csiNode) adopt() {
	targets, err := n.mounts.copies()
	if err != nil {
		slog.Error("Could not read the mounts of the kernel", "error", err)
	}
	for _, path := range targets {
		if n.podUID(path) == "" {
			continue
		}
		b, err := n.current(path)
		if err == nil && b != (binding{}) {
			err = n.holds.guard(path, b.Source)
		}
		if err != nil {
			slog.Error("Could not lock a mounted copy", "target", path, "error", err)
			go n.openLater(path)
		}
	}
}

// openLater tries again to hold a mounted copy, until that works or the mount is
// gone. Without it, the last program that closes the database deletes the log,
// and the agent can move the files. The file system announces nothing about most
// errors, so this runs on a timer.
func (n *csiNode) openLater(path string) {
	began := time.Now()
	for pause := time.Second; ; pause = min(2*pause, time.Minute) {
		select {
		case <-n.ctx.Done():
			return
		case <-time.After(pause):
		}
		op := &operation{done: make(chan struct{})}
		if _, busy := n.active.LoadOrStore(path, op); busy {
			continue
		}
		err := n.openAgain(path)
		n.finish(path, op)
		if err == nil {
			return
		}
		slog.Log(n.ctx, levelOf(err, time.Since(began)), "Could not hold a mounted copy", "target", path, "after", pause, "error", err)
	}
}

// levelOf says how bad it is that a copy does not open. The agent starts together with the
// plugin, and has the lock while SQLite reads the whole log. With a long log, that takes
// longer than the plugin waits for a lock, so only a lock that lasts is an error.
func levelOf(err error, waited time.Duration) slog.Level {
	if errors.Is(err, sqlite3.BUSY) && waited < time.Minute {
		return slog.LevelInfo
	}
	return slog.LevelError
}

// openAgain has nothing to do when the target is not mounted any more.
func (n *csiNode) openAgain(path string) error {
	b, err := n.current(path)
	if err != nil || b == (binding{}) {
		return err
	}
	if r, err := n.read(path); err == nil && r.UID != "" && r.Binding.Source == b.Source {
		return n.reopen(r)
	}
	targets, err := n.mounts.copies()
	if err != nil {
		return err
	}
	if !slices.Contains(targets, path) {
		return nil
	}
	return n.holds.guard(path, b.Source)
}
