package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
	"golang.org/x/sys/unix"
)

// ownFiles opens the files of a copy, and never what a link in their place
// points to. Root in a container can put anything in its directory, and swap it
// at any time. The driver resolves a link in the name of the database before it
// opens the file, and so could open the copy of another Database. It opens the
// last part of a path with O_NOFOLLOW, for the log and the shared memory too.
//
// The names above the directory need no such care. A container gets only the
// directory itself, so it cannot rename that or what is above it.
type ownFiles struct {
	vfs.VFSFilename
	dir string // of the copy
}

func filesIn(dir string) ownFiles { return ownFiles{vfs.Find("").(vfs.VFSFilename), dir} }

// ErrNotRegular means that a program put a link, a pipe, or a device in the
// place of a file of the copy.
var ErrNotRegular = errors.New("this is no regular file, so the agent does not open it")

// FullPathname resolves the directory only.
func (ownFiles) FullPathname(name string) (string, error) {
	dir, err := filepath.EvalSymlinks(filepath.Dir(name))
	if err != nil {
		return "", err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(name)), nil
}

func (o ownFiles) OpenFilename(name *vfs.Filename, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	if name == nil {
		return &temporaryFile{dir: o.dir}, flags, nil
	}
	// The open of a pipe to read only would wait for its other end.
	if _, err := regular(name.String()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, flags, errors.Join(sqlite3.CANTOPEN, err)
	}
	f, got, err := o.VFSFilename.OpenFilename(name, flags)
	if err != nil {
		return nil, flags, err
	}
	// It could be another file since the first look, so ask the open one.
	// SQLite has not read or written it yet.
	fd, err := o.expected(f, name, flags)
	if err != nil {
		return nil, flags, errors.Join(sqlite3.CANTOPEN, err, f.Close())
	}
	return realFile{f, fd, name.String(), failIO.Load() != nil || failReadahead.Load() != nil}, got, nil
}

func (ownFiles) expected(f vfs.File, name *vfs.Filename, flags vfs.OpenFlag) (fd uintptr, err error) {
	open, ok := f.(interface {
		Stat() (os.FileInfo, error)
		Fd() uintptr
	})
	if !ok {
		return 0, errors.New("the driver gave a file without an inode")
	}
	info, err := open.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, ErrNotRegular
	}
	want := name.URIParameter("inode")
	if flags&vfs.OPEN_MAIN_DB != 0 && want != "" && want != strconv.FormatUint(inodeOf(info), 10) {
		return 0, ErrReplaced
	}
	return open.Fd(), nil
}

func regular(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", path, ErrNotRegular)
	}
	return info, err
}

func inodeOf(info os.FileInfo) uint64 { return info.Sys().(*syscall.Stat_t).Ino }

// openRegular is for the files that the store opens without SQLite. O_NONBLOCK
// has no effect on a regular file.
func openRegular(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o666)
	if err != nil {
		if _, other := regular(path); errors.Is(other, ErrNotRegular) {
			return nil, other // The error for a link says "too many levels of symbolic links".
		}
		return nil, err
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(fmt.Errorf("%s: %w", path, ErrNotRegular), err, f.Close())
	}
	return f, nil
}

// uri is what SQLite opens. It refuses a file with another inode.
func uri(dir string, inode uint64) string {
	// SQLite does not say for which database a temporary file is, so each directory has
	// its own VFS. The name stays registered, and there is one for each copy.
	name := "liken-copy-" + dir
	vfs.Register(name, filesIn(dir))
	return uriWith(name, dir, inode)
}

func uriWith(vfs, dir string, inode uint64) string {
	q := url.Values{"vfs": {vfs}, "inode": {strconv.FormatUint(inode, 10)}}
	// SQLite does not take a plus sign for a space.
	query := strings.ReplaceAll(q.Encode(), "+", "%20")
	return (&url.URL{Scheme: "file", Path: filepath.Join(dir, FileName), RawQuery: query}).String()
}

// Sizes is what the directory of a copy has now.
type Sizes struct {
	Inode         uint64
	Database, Log int64 // bytes
}

// Look reads the inode and the sizes without opening a file or following a
// link. A copy without a log has the size 0 there. The error is os.ErrNotExist
// when there is no database, and ErrNotRegular when something else is in the
// place of a file.
func Look(dir string) (Sizes, error) {
	database, err := regular(filepath.Join(dir, FileName))
	if err != nil {
		return Sizes{}, err
	}
	s := Sizes{Inode: inodeOf(database), Database: database.Size()}
	log, err := regular(filepath.Join(dir, FileName+"-wal"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return Sizes{}, err
	}
	s.Log = log.Size()
	copies, err := laterLogs(dir)
	for _, name := range copies {
		if info, err := os.Lstat(name); err == nil {
			s.Log += info.Size()
		}
	}
	return s, err
}

// OpenToRead gives a connection that refuses to write, for the agent. ctx can
// have the limit of its memory, and its end interrupts a statement. The driver
// panics when SQLite gets no memory, here too.
//
// The kernel would let it write: opening the database only to read it could
// wait without end when a program swaps a pipe into its place.
func OpenToRead(ctx context.Context, dir string) (*sqlite3.Conn, error) {
	return openToRead(ctx, dir, "rw")
}

// OpenReadOnly is OpenToRead with a database that the kernel protects too, for
// a statement that a person wrote. The open can wait for a pipe, so only a
// process that ends by itself may call it.
func OpenReadOnly(ctx context.Context, dir string) (*sqlite3.Conn, error) {
	return openToRead(ctx, dir, "ro")
}

func openToRead(ctx context.Context, dir, mode string) (_ *sqlite3.Conn, err error) {
	// SQLite would make a missing log, with an owner that no program expects.
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := regular(filepath.Join(dir, FileName+suffix)); err != nil {
			return nil, err
		}
	}
	now, err := Look(dir)
	if err != nil {
		return nil, err
	}
	c, err := sqlite3.OpenContext(ctx, uri(dir, now.Inode)+"&mode="+mode)
	if err != nil {
		return nil, err
	}
	done := false
	defer func() {
		if !done { // also when the driver panics
			err = errors.Join(err, c.Close())
		}
	}()
	if err := keepFiles(c); err != nil {
		return nil, err
	}
	c.SetInterrupt(ctx)
	for option, on := range map[sqlite3.DBConfig]bool{
		sqlite3.DBCONFIG_TRUSTED_SCHEMA: false,
		sqlite3.DBCONFIG_DEFENSIVE:      true,
	} {
		if _, err := c.Config(option, on); err != nil {
			return nil, err
		}
	}
	// integrity_check looks at each CHECK unless the database is read-only, and
	// a merge can make a row that a CHECK refuses.
	if err := c.Exec(`PRAGMA query_only = ON; PRAGMA ignore_check_constraints = ON`); err != nil {
		return nil, err
	}
	done = true
	return c, nil
}

// Held is the three files of a copy, for a reader with another SQLite library,
// which follows links and has no way to refuse them.
type Held struct {
	files  []*os.File
	before map[fileID]int
}

type fileID struct{ device, inode uint64 }

// Hold opens the files, and refuses anything that is no regular file. Call it
// before the other library opens Name.
func Hold(dir string) (_ *Held, err error) {
	h := &Held{}
	defer func() {
		if err != nil {
			err = errors.Join(err, h.Close())
		}
	}()
	if h.before, err = openNow(); err != nil {
		return nil, err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		f, err := openRegular(filepath.Join(dir, FileName+suffix), os.O_RDONLY)
		if err != nil {
			return nil, err
		}
		h.files = append(h.files, f)
	}
	return h, nil
}

// Name is the plain path. A path through /proc/self/fd is no better: SQLite
// resolves every link in a path, and that one too, before it opens the file.
func (h *Held) Name() string { return h.files[0].Name() }

// Verify reports ErrReplaced when the process opened a regular file since Hold
// that is none of the three. Call it after the first read, because SQLite opens
// the log then, and before any use of what it read. It is only for a process
// that opens no other files in that time.
func (h *Held) Verify() error {
	now, err := openNow()
	if err != nil {
		return err
	}
	for _, f := range h.files {
		info, err := f.Stat()
		if err != nil {
			return err
		}
		stat := info.Sys().(*syscall.Stat_t)
		delete(now, fileID{uint64(stat.Dev), stat.Ino})
	}
	for id, count := range now {
		if count > h.before[id] {
			return ErrReplaced
		}
	}
	return nil
}

// Close comes after the other library closed its connection. That library could
// use POSIX locks, and closing any descriptor of a file drops those.
func (h *Held) Close() (err error) {
	for _, f := range h.files {
		err = errors.Join(err, f.Close())
	}
	return err
}

// openNow counts the descriptors of every regular file that the process has
// open. The runtime of Go has some of its own, such as the CPU limit of the cgroup.
func openNow() (map[fileID]int, error) {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return nil, err
	}
	files := map[fileID]int{}
	for _, e := range entries {
		fd, err := strconv.Atoi(e.Name())
		if err != nil {
			return nil, err
		}
		var stat unix.Stat_t
		if unix.Fstat(fd, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFREG {
			files[fileID{uint64(stat.Dev), stat.Ino}]++
		}
	}
	return files, nil
}
