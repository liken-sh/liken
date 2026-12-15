package hardware

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

// CatalogPath is in the host's read-only mount in machine-operator.
// The facts watch has no work to do when init writes the catalog.
const CatalogPath = "/run/liken/hardware.gz"

// KernelRelease identifies the module tree of the running kernel.
func KernelRelease() string {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return "unknown"
	}
	return unix.ByteSliceToString(u.Release[:])
}

const catalogVersion = 1

// Init and machine-operator ship the same PCI names. Only the
// module indexes are missing from the operator image.
type catalogFile struct {
	Version int
	Kernel  string
	Aliases []aliasEntry
	Shipped map[string]bool
	Builtin map[string]bool
}

func (f *catalogFile) validate(release string) error {
	if f.Version != catalogVersion {
		return fmt.Errorf("hardware catalog version %d, want %d", f.Version, catalogVersion)
	}
	if f.Kernel != release || release == "" || release == "unknown" {
		return fmt.Errorf("hardware catalog for kernel %q, running %q", f.Kernel, release)
	}
	if len(f.Aliases) == 0 || f.Shipped == nil || f.Builtin == nil {
		return errors.New("hardware catalog lacks aliases, shipped modules or built-ins")
	}
	for _, e := range f.Aliases {
		if !e.valid() {
			return errors.New("invalid alias in the hardware catalog")
		}
	}
	for _, set := range []map[string]bool{f.Shipped, f.Builtin} {
		for name, present := range set {
			if !present || name == "" || strings.ContainsAny(name, "-/ \t\r\n\x00") {
				return fmt.Errorf("invalid module %q in the hardware catalog", name)
			}
		}
	}
	return nil
}

// Write publishes the catalog by rename before k3s starts. Keep the
// compressed bytes on tmpfs. gzip also checks for damage on the way in.
func (c *Catalog) Write(path, release string) error {
	f := catalogFile{Version: catalogVersion, Kernel: release, Shipped: c.Shipped, Builtin: c.Builtin}
	if c.Aliases != nil {
		f.Aliases = c.Aliases.entries
	}
	if err := f.validate(release); err != nil {
		return err
	}
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if err := json.NewEncoder(w).Encode(f); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return machine.WriteDurable(path, buf.Bytes())
}

// CatalogReader reuses the decoded catalog between refreshes. A
// missing or damaged replacement must still invalidate the report.
// One reconciliation loop owns the reader.
type CatalogReader struct {
	info    os.FileInfo
	catalog *Catalog
}

// Read checks the catalog against the running kernel.
func (r *CatalogReader) Read(path string) (*Catalog, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if r.info != nil && os.SameFile(info, r.info) && info.Size() == r.info.Size() && info.ModTime() == r.info.ModTime() {
		return r.catalog, nil
	}
	c, err := readCatalog(file, KernelRelease())
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	r.info, r.catalog = info, c
	return c, nil
}

func readCatalog(file io.Reader, release string) (*Catalog, error) {
	r, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var f catalogFile
	// Read to EOF to verify the checksum even if the last JSON token
	// and the checksum arrived in separate reads.
	limit := &io.LimitedReader{R: r, N: 32 << 20}
	dec := json.NewDecoder(limit)
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); err != nil && err != io.EOF {
		return nil, err
	} else if err == nil || limit.N == 0 {
		return nil, errors.New("excess data in the hardware catalog")
	}
	if err := f.validate(release); err != nil {
		return nil, err
	}
	return &Catalog{Aliases: &AliasTable{entries: f.Aliases}, Shipped: f.Shipped, Builtin: f.Builtin}, nil
}
