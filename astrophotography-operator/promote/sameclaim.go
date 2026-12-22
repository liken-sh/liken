package promote

// When the outbox and the archive are one claim, an archived file can
// match the outbox's pattern <Camera>/<Reservation>/<Target>. A run that
// took it for a new frame would move it away from the path that its
// catalog line records.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/liken-sh/liken/astrophotography-operator/catalog"
)

// ofArchive reports whether a file of the claim, relative to its root,
// is in the directory of the archive. The first directory of
// archive.path belongs to the archive, unless a Camera has the same
// name. Then the Camera's new frames are under it too, and only a
// catalog tells them apart (archives.holds). The same is true when
// archive.path is empty.
//
// The run asks this only about a file that no catalog records. A Job
// that is killed between the rename and the catalog line leaves such a
// file in the archive.
func (r *run) ofArchive(file string) bool {
	own, _, _ := strings.Cut(filepath.Clean(r.Path), "/")
	first, _, _ := strings.Cut(file, "/")
	_, camera := r.Cameras[own]
	return r.SameClaim && first == own && !camera
}

// archives holds the catalogs that the outbox claim contains, by the
// directory that is their archive.path, relative to the claim's root.
type archives struct {
	root     string
	catalogs map[string][]*catalog.Catalog
}

// holds reports whether a catalog in the claim has a line for a file,
// given relative to the claim's root. Such a file is archived. The
// catalog can be another target's, and that target can have another
// archive.path, so holds looks in every directory above the file. It
// does not ask whether the archive is on the outbox's claim, because two
// claims can be one directory of a share.
func (a archives) holds(file string) (bool, error) {
	for dir := filepath.Dir(file); ; dir = filepath.Dir(dir) {
		catalogs, err := a.in(dir)
		if err != nil {
			return false, err
		}
		inArchive, _ := filepath.Rel(dir, file)
		if slices.ContainsFunc(catalogs, func(c *catalog.Catalog) bool { return c.Holds(inArchive) }) {
			return true, nil
		}
		if dir == "." {
			return false, nil
		}
	}
}

// in returns the catalogs of the archive at a directory of the claim.
// Most directories are no archive and have none.
func (a archives) in(dir string) ([]*catalog.Catalog, error) {
	if catalogs, read := a.catalogs[dir]; read {
		return catalogs, nil
	}
	entries, err := os.ReadDir(filepath.Join(a.root, dir, catalog.Dir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var catalogs []*catalog.Catalog
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".jsonl" {
			continue
		}
		read, err := catalog.ReadFile(filepath.Join(a.root, dir, catalog.Dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		catalogs = append(catalogs, read)
	}
	a.catalogs[dir] = catalogs
	return catalogs, nil
}
