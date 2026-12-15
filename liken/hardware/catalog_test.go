package hardware

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func moduleFile(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func moduleImage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	moduleFile(t, dir, "modules.alias", stickAliases+"alias usb:* built-in\n")
	moduleFile(t, dir, "modules.builtin", "kernel/built-in.ko\n")
	moduleFile(t, dir, "modules.dep", "usb-storage.ko.zst:\nuas.ko: usb-storage.ko.zst\n")
	moduleFile(t, dir, "usb-storage.ko.zst", "driver")
	return dir
}

func TestCatalogRequiresEveryIndex(t *testing.T) {
	for _, name := range []string{"modules.alias", "modules.builtin", "modules.dep"} {
		t.Run(name, func(t *testing.T) {
			dir := moduleImage(t)
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			if c, err := LoadCatalog(dir, ""); err == nil || c != nil {
				t.Errorf("got catalog %v and error %v with no %s, want an error", c, err, name)
			}
		})
	}
}

func TestCatalogRejectsIncompleteIndexes(t *testing.T) {
	for _, tc := range []struct{ name, file, data string }{
		{"no aliases", "modules.alias", "# just a comment\n"},
		{"broken alias", "modules.alias", stickAliases + "alias usb:*\n"},
		{"no dependencies", "modules.dep", ""},
		{"broken dependency", "modules.dep", "usb-storage.ko:\nuas.ko\n"},
		{"path outside the image", "modules.dep", "../uas.ko:\n"},
		{"broken built-in", "modules.builtin", "kernel/broken\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := moduleImage(t)
			moduleFile(t, dir, tc.file, tc.data)
			if c, err := LoadCatalog(dir, ""); err == nil || c != nil {
				t.Errorf("got catalog %v and error %v with incomplete %s, want an error", c, err, tc.file)
			}
		})
	}
}

func TestCatalogCannotEstablishAbsenceWhenStatFails(t *testing.T) {
	dir := moduleImage(t)
	if err := os.Symlink("uas.ko", filepath.Join(dir, "uas.ko")); err != nil {
		t.Fatal(err)
	}
	if c, err := LoadCatalog(dir, ""); err == nil || c != nil {
		t.Errorf("got catalog %v and error %v for a symlink loop, want an error", c, err)
	}
}

func TestCatalogRequiresAnIndexEntryForEachAlias(t *testing.T) {
	dir := moduleImage(t)
	moduleFile(t, dir, "modules.dep", "usb-storage.ko.zst:\n")
	if _, err := LoadCatalog(dir, ""); err == nil {
		t.Error("got a catalog with no entry for uas in modules.dep")
	}
}

func writeCatalog(t *testing.T, path string, c *Catalog) {
	t.Helper()
	if err := c.Write(path, KernelRelease()); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogPreservesOrderAndAdvice(t *testing.T) {
	dir := moduleImage(t)
	moduleFile(t, dir, "pci.ids", "1af4  Red Hat, Inc.\n\t1050  Virtio 1.0 GPU\n")
	host, err := LoadCatalog(dir, filepath.Join(dir, "pci.ids"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "hardware.gz")
	writeCatalog(t, path, host)

	var reader CatalogReader
	pod, err := reader.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if pod.PCI != nil {
		t.Error("the catalog carried a second copy of the operator's PCI names")
	}
	got := pod.Unclaimed([]Device{{Bus: "usb", Modalias: stickModalias}}, nil)
	if len(got) != 1 || !slices.Equal(got[0].Candidates, []string{"usb_storage", "uas"}) || got[0].Message != "declare usb_storage in spec.modules" {
		t.Errorf("got %+v, want usb_storage then uas, with usb_storage shipped", got)
	}
}

func TestCatalogReaderSeesReplacementsAndFailures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hardware.gz")
	c := catalog(t, stickAliases, nil, nil)
	var reader CatalogReader
	if _, err := reader.Read(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got error %v before publication, want file not found", err)
	}
	writeCatalog(t, path, c)
	first, err := reader.Read(path)
	if err != nil || first.PCI != nil {
		t.Fatalf("got catalog %+v and error %v, want success without PCI names", first, err)
	}
	if same, err := reader.Read(path); same != first || err != nil {
		t.Errorf("unchanged catalog was reloaded or failed with %v", err)
	}
	if err := os.Truncate(path, 4); err != nil {
		t.Fatal(err)
	}
	if got, err := reader.Read(path); got != nil || err == nil {
		t.Errorf("got %+v and error %v after truncation, want an error", got, err)
	}
	c.Shipped["uas"] = true
	writeCatalog(t, path, c)
	if got, err := reader.Read(path); err != nil || !got.Shipped["uas"] {
		t.Errorf("got %+v and error %v after replacement, want uas aboard", got, err)
	}
}

func TestCatalogReaderRejectsWrongKernelAndBadChecksum(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hardware.gz")
	c := catalog(t, stickAliases, nil, nil)
	writeCatalog(t, path, c)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readCatalog(bytes.NewReader(raw), "another-kernel"); err == nil {
		t.Error("accepted a catalog for a different kernel")
	}
	raw[len(raw)-8] ^= 1
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var reader CatalogReader
	if _, err := reader.Read(path); !errors.Is(err, gzip.ErrChecksum) {
		t.Errorf("got %v with bad checksum, want gzip.ErrChecksum", err)
	}
}

func TestReaderRejectsIncompleteAndIncompatibleCatalogs(t *testing.T) {
	for _, tc := range []struct {
		name      string
		breakFile func(*catalogFile)
	}{
		{"wrong version", func(f *catalogFile) { f.Version++ }},
		{"empty aliases", func(f *catalogFile) { f.Aliases = nil }},
		{"empty module name", func(f *catalogFile) { f.Aliases[0].Module = "" }},
		{"missing shipped modules", func(f *catalogFile) { f.Shipped = nil }},
		{"missing built-ins", func(f *catalogFile) { f.Builtin = nil }},
		{"unnormalized module", func(f *catalogFile) { f.Shipped["usb-storage"] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := catalogFile{Version: catalogVersion, Kernel: "7.3.8", Aliases: []aliasEntry{{Pattern: "usb:*", Module: "uas"}}, Shipped: map[string]bool{}, Builtin: map[string]bool{}}
			tc.breakFile(&f)
			var buf bytes.Buffer
			w := gzip.NewWriter(&buf)
			if err := json.NewEncoder(w).Encode(f); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if c, err := readCatalog(&buf, f.Kernel); err == nil || c != nil {
				t.Errorf("got catalog %+v and error %v, want rejection", c, err)
			}
		})
	}
}
