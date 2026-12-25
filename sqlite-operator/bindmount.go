package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"k8s.io/apimachinery/pkg/util/validation"
)

type fileID struct{ Device, Inode uint64 }

type binding struct {
	Source fileID
	Flags  uint64
}

type mountTable interface {
	inspect(target *os.File) (binding, error)
	bind(source, target *os.File, flags uint64) error
	detach(target *os.File) error
	// copies lists the targets that have the directory of a copy.
	copies() ([]string, error)
}

type kernel struct{}

func identityOf(dir *os.File) (fileID, error) {
	var stat unix.Stat_t
	err := unix.Fstat(int(dir.Fd()), &stat)
	return fileID{uint64(stat.Dev), stat.Ino}, err
}

const restrictions = unix.MOUNT_ATTR_NOSUID | unix.MOUNT_ATTR_NODEV | unix.MOUNT_ATTR_NOEXEC

func (kernel) inspect(target *os.File) (binding, error) {
	fd := int(target.Fd())
	var stat unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_BASIC_STATS, &stat); err != nil {
		return binding{}, err
	}
	if stat.Attributes_mask&unix.STATX_ATTR_MOUNT_ROOT == 0 {
		return binding{}, errors.New("kernel cannot identify mount roots")
	}
	if stat.Attributes&unix.STATX_ATTR_MOUNT_ROOT == 0 {
		return binding{}, nil
	}
	var fs unix.Statfs_t
	if err := unix.Fstatfs(fd, &fs); err != nil {
		return binding{}, err
	}
	// Linux uses the same low four bits in statfs and mount_setattr.
	flags := uint64(fs.Flags) & (restrictions | unix.MOUNT_ATTR_RDONLY)
	id, err := identityOf(target)
	return binding{id, flags}, err
}

func (kernel) bind(source, target *os.File, flags uint64) error {
	// Apply all restrictions off the mount tree. A failed mount_setattr
	// must never leave a writable bind at a read-only target.
	fd, err := unix.OpenTree(int(source.Fd()), "", unix.AT_EMPTY_PATH|unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.MountSetattr(fd, "", unix.AT_EMPTY_PATH, &unix.MountAttr{Attr_set: flags}); err != nil {
		return err
	}
	return unix.MoveMount(fd, "", int(target.Fd()), "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH)
}

func (kernel) detach(target *os.File) error {
	// umount2 only takes paths. Resolve the pinned mount through procfs.
	return unix.Unmount(fmt.Sprintf("/proc/self/fd/%d", target.Fd()), unix.MNT_DETACH)
}

func (kernel) copies() ([]string, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	return copiesIn(string(data)), nil
}

// copiesIn reads the lines of mountinfo. The fourth field is the directory in
// its file system that a mount shows, under the name that it has now.
func copiesIn(mountinfo string) (targets []string) {
	for line := range strings.Lines(mountinfo) {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		parent, name := filepath.Split(fields[3])
		_, err := parseUID(name)
		_, kept := keptCopyOf(name)
		if strings.HasSuffix(parent, "/copies/") && err == nil || strings.HasSuffix(parent, "/kept/") && kept {
			targets = append(targets, fields[4])
		}
	}
	return targets
}

func identityAt(path string) (fileID, error) {
	dir, err := directory(path)
	if err != nil {
		return fileID{}, err
	}
	defer dir.Close()
	return identityOf(dir)
}

func directory(path string) (*os.File, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
		Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, fmt.Errorf("opening directory %q without links: %w", path, err)
	}
	return os.NewFile(uintptr(fd), path), nil
}

func (n *csiNode) podUID(path string) string {
	rest, ok := strings.CutPrefix(path, n.pods+"/")
	if !ok || len(path) >= unix.PathMax {
		return ""
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 5 || len(validation.IsDNS1123Label(parts[0])) != 0 ||
		parts[1] != "volumes" || parts[2] != "kubernetes.io~csi" ||
		len(validation.IsDNS1123Label(parts[3])) != 0 || parts[4] != "mount" {
		return ""
	}
	return parts[0]
}

// The kubelet creates the parent for its volume metadata. Only the
// last component belongs to this driver.
func makeTarget(path string) (*os.File, error) {
	parent, err := directory(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if err := unix.Mkdirat(int(parent.Fd()), "mount", 0755); err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, err
	}
	return directory(path)
}

func (n *csiNode) current(path string) (binding, error) {
	dir, err := directory(path)
	if errors.Is(err, unix.ENOENT) {
		return binding{}, nil
	}
	if err != nil {
		return binding{}, err
	}
	defer dir.Close()
	return n.mounts.inspect(dir)
}

func (n *csiNode) unmount(path string) error {
	// A stale target may have stacked binds from an older driver. Bound
	// the work even if another process keeps installing mounts.
	for range 16 {
		target, err := directory(path)
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		if err != nil {
			return err
		}
		b, err := n.mounts.inspect(target)
		if err == nil && b != (binding{}) {
			err = n.mounts.detach(target)
		}
		target.Close()
		if err != nil {
			return err
		}
		if b == (binding{}) {
			return nil
		}
	}
	return fmt.Errorf("too many mounts at %q", path)
}

func removeTarget(path string) error {
	parent, err := directory(filepath.Dir(path))
	if err == nil {
		defer parent.Close()
		err = unix.Unlinkat(int(parent.Fd()), "mount", unix.AT_REMOVEDIR)
	}
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}
