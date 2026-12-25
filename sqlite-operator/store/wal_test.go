package store

import (
	"net/url"
	"testing"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
)

// A checkpoint lets SQLite reuse the log. Its final length misses both
// those writes and pages written twice when the cache spills.
type walMeter struct {
	vfs.VFSFilename
	bytes int64
}

func (m *walMeter) OpenFilename(name *vfs.Filename, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	f, got, err := m.VFSFilename.OpenFilename(name, flags)
	if err == nil && flags&vfs.OPEN_WAL != 0 {
		f = &meteredLog{f, m}
	}
	return f, got, err
}

type meteredLog struct {
	vfs.File
	meter *walMeter
}

func (f *meteredLog) WriteAt(p []byte, off int64) (int, error) {
	n, err := f.File.WriteAt(p, off)
	f.meter.bytes += int64(n)
	return n, err
}

type meteredFiles struct{ *dirFiles }

func (f meteredFiles) name() string {
	path := url.URL{Scheme: "file", Path: f.dirFiles.path(), RawQuery: "vfs=measure"}
	return path.String()
}

func measureFile(b *testing.B, dir, schema string) (*Store, *sqlite3.Conn, *walMeter) {
	m := &walMeter{VFSFilename: vfs.Find("").(vfs.VFSFilename)}
	vfs.Register("measure", m)
	b.Cleanup(func() { vfs.Unregister("measure") })
	files := meteredFiles{&dirFiles{dir: dir}}
	s, err := open(b.Context(), Options{Dir: dir, Schema: readSchema(b, schema), BootID: testBoot}, files)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := s.Close(); err != nil {
			b.Error(err)
		}
	})
	c, err := openProgram(files.name())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { c.Close() })
	must(b, c, "PRAGMA synchronous = NORMAL")
	return s, c, m
}
