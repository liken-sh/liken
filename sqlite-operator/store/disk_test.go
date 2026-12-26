package store

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
)

// disk is a file system in memory that remembers the order of the writes
// and the syncs, so a test can cut the power at any of them. The shared
// memory is a real file, because SQLite maps it. No power cut needs it.
type disk struct {
	name   string
	shared string

	mu    sync.Mutex
	files map[string][]byte
	log   []diskStep
	lies  bool  // the drive reports a sync and does nothing
	fault fault // of a read, a write, or an open
	locks map[*diskFile]vfs.LockLevel
}

type diskStep struct {
	file string
	at   int64
	data []byte
	kind diskKind
}

type diskKind int

const (
	diskWrite diskKind = iota
	diskTruncate
	diskSync
	diskDelete
)

var disks atomic.Int64

func newDisk(t testing.TB) *disk {
	d := &disk{name: fmt.Sprint("disk-", disks.Add(1)), files: map[string][]byte{}, locks: map[*diskFile]vfs.LockLevel{}}
	d.shared = filepath.Join(t.TempDir(), d.name)
	t.Cleanup(func() { vfs.Unregister(d.name) }) // Otherwise SQLite keeps every write of it.
	return d
}

func (d *disk) step(s diskStep) { d.log = append(d.log, s) }

func (d *disk) Open(name string, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fault.happens() {
		return nil, flags, sqlite3.CANTOPEN
	}
	if _, ok := d.files[name]; !ok {
		if flags&vfs.OPEN_CREATE == 0 {
			return nil, flags, sqlite3.CANTOPEN
		}
		d.files[name] = nil
	}
	return &diskFile{disk: d, name: name, memory: vfs.NewSharedMemory(d.shared+"-shm", flags)}, flags, nil
}

func (d *disk) Delete(name string, _ bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.files, name)
	d.step(diskStep{file: name, kind: diskDelete})
	return nil
}

func (d *disk) Access(name string, _ vfs.AccessFlag) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.files[name]
	return ok, nil
}

func (d *disk) FullPathname(name string) (string, error) { return name, nil }

type diskFile struct {
	disk    *disk
	name    string
	memory  vfs.SharedMemory
	persist bool
}

func (f *diskFile) SharedMemory() vfs.SharedMemory { return f.memory }
func (f *diskFile) PersistWAL() bool               { return f.persist }
func (f *diskFile) SetPersistWAL(on bool)          { f.persist = on }

func (f *diskFile) Close() error {
	if f.memory != nil {
		f.memory.Close()
	}
	return f.Unlock(vfs.LOCK_NONE)
}

func (f *diskFile) ReadAt(p []byte, at int64) (int, error) {
	f.disk.mu.Lock()
	defer f.disk.mu.Unlock()
	if f.disk.fault.happens() {
		return 0, sqlite3.IOERR_READ
	}
	data := f.disk.files[f.name]
	if at >= int64(len(data)) {
		return 0, io.EOF
	}
	n := copy(p, data[at:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// put returns data with p written at a place, as a new slice when it grows.
func putAt(data, p []byte, at int64) []byte {
	if need := int(at) + len(p); need > len(data) {
		data = append(data, make([]byte, need-len(data))...)
	}
	copy(data[at:], p)
	return data
}

func (f *diskFile) WriteAt(p []byte, at int64) (int, error) {
	f.disk.mu.Lock()
	defer f.disk.mu.Unlock()
	if f.disk.fault.happens() {
		return 0, sqlite3.IOERR_WRITE
	}
	f.disk.files[f.name] = putAt(f.disk.files[f.name], p, at)
	f.disk.step(diskStep{file: f.name, at: at, data: append([]byte{}, p...)})
	return len(p), nil
}

func (f *diskFile) Truncate(size int64) error {
	f.disk.mu.Lock()
	defer f.disk.mu.Unlock()
	data := f.disk.files[f.name]
	f.disk.files[f.name] = data[:min(int(size), len(data))]
	f.disk.step(diskStep{file: f.name, at: size, kind: diskTruncate})
	return nil
}

func (d *disk) sync(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.lies {
		d.step(diskStep{file: name, kind: diskSync})
	}
}

func (f *diskFile) Sync(vfs.SyncFlag) error { f.disk.sync(f.name); return nil }

func (f *diskFile) Size() (int64, error) {
	f.disk.mu.Lock()
	defer f.disk.mu.Unlock()
	return int64(len(f.disk.files[f.name])), nil
}

func (f *diskFile) Lock(level vfs.LockLevel) error {
	f.disk.mu.Lock()
	defer f.disk.mu.Unlock()
	for other, held := range f.disk.locks {
		if other != f && other.name == f.name && (held == vfs.LOCK_EXCLUSIVE || level == vfs.LOCK_EXCLUSIVE || level == held && level == vfs.LOCK_RESERVED) {
			return sqlite3.BUSY
		}
	}
	f.disk.locks[f] = level
	return nil
}

func (f *diskFile) Unlock(level vfs.LockLevel) error {
	f.disk.mu.Lock()
	defer f.disk.mu.Unlock()
	if level == vfs.LOCK_NONE {
		delete(f.disk.locks, f)
	} else {
		f.disk.locks[f] = level
	}
	return nil
}

func (f *diskFile) CheckReservedLock() (bool, error)                { return false, nil }
func (f *diskFile) SectorSize() int                                 { return 512 }
func (f *diskFile) DeviceCharacteristics() vfs.DeviceCharacteristic { return 0 }

// cut is the disk after the power fails at a step. What was synced is there.
// Each sector of 512 bytes that was written later is there or not.
func (d *disk) cut(t testing.TB, steps int, r *rand.Rand) *disk {
	synced := map[string]int{}
	for i, s := range d.log[:steps] {
		if s.kind == diskSync {
			synced[s.file] = i
		}
	}
	image := newDisk(t)
	for i, s := range d.log[:steps] {
		data := image.files[s.file]
		survives := func() bool { return i < synced[s.file] || r.IntN(2) == 0 }
		switch s.kind {
		case diskSync:
			continue
		case diskDelete:
			delete(image.files, s.file)
			continue
		case diskTruncate:
			if survives() {
				data = data[:min(int(s.at), len(data))]
			}
		case diskWrite:
			for at := 0; at < len(s.data); at += 512 {
				if survives() {
					data = putAt(data, s.data[at:min(at+512, len(s.data))], s.at+int64(at))
				}
			}
		}
		image.files[s.file] = data
	}
	return image
}

// replay applies the first steps to the files, and returns them.
func (d *disk) replay(steps int) map[string][]byte {
	for _, s := range d.log[:steps] {
		data := d.files[s.file]
		switch s.kind {
		case diskWrite:
			d.files[s.file] = putAt(data, s.data, s.at)
		case diskTruncate:
			d.files[s.file] = data[:min(int(s.at), len(data))]
		case diskDelete:
			delete(d.files, s.file)
		case diskSync:
		}
	}
	return d.files
}

// diskFiles gives a store on the disk.
type diskFiles struct{ disk *disk }

const diskDatabase = "/copy.db"

func (f diskFiles) inPlace() error { return nil }
func (f diskFiles) stay() error    { return nil }
func (f diskFiles) path() string   { return diskDatabase }
func (f diskFiles) name() string   { return "file:" + diskDatabase + "?vfs=" + f.disk.name }

func (f diskFiles) prepare() error {
	vfs.Register(f.disk.name, f.disk)
	f.disk.mu.Lock()
	defer f.disk.mu.Unlock()
	if _, ok := f.disk.files[diskDatabase]; !ok {
		f.disk.files[diskDatabase] = nil
	}
	return nil
}

func (f diskFiles) sync() error {
	f.disk.sync(diskDatabase + "-wal")
	f.disk.sync(diskDatabase)
	return nil
}

func (f diskFiles) again() (sync, done func() error, err error) {
	return f.sync, func() error { return nil }, nil
}

func (f diskFiles) ready() error                            { return nil }
func (f diskFiles) later(context.Context) ([]string, error) { return nil, nil }
func (f diskFiles) inode() (int64, error)                   { return 1, nil }
func (f diskFiles) pending() int                            { return pendingUnsure }
func (f diskFiles) allMoved() string {
	memory, err := os.Open(f.disk.shared + "-shm")
	if err != nil {
		return ""
	}
	defer memory.Close()
	return allMoved(memory)
}
func (f diskFiles) logSize() (int64, error) {
	f.disk.mu.Lock()
	defer f.disk.mu.Unlock()
	return int64(len(f.disk.files[diskDatabase+"-wal"])), nil
}
func (f diskFiles) blocks() int64 { return pendingUnsure }
func (f diskFiles) close() error  { return nil }
