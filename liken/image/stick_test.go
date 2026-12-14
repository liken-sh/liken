package image

// Tests for the install stick, read back the way firmware would:
// find the ESP in the partition table, open the filesystem inside
// it, and check every file that the boot path and the installer
// depend on.

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/liken/disks"
	"github.com/liken-sh/liken/liken/machine"
)

// stickFixture builds a release directory (with the boot menu
// artifact that the stick requires) and a real two-machine layer,
// and runs Stick over them.
func stickFixture(t *testing.T, consoles []string) (string, *disks.FATVolume) {
	t.Helper()
	releaseDir := releaseFixtureWith(t, map[string]string{
		"vmlinuz":             "kernel bytes",
		"liken.sqfs":          "system image bytes",
		"boot.cpio":           "boot archive bytes",
		"microcode.cpio":      "early microcode bytes",
		"liken":               "toolkit bytes",
		"systemd-bootx64.efi": "boot menu program bytes",
	})
	layer := filepath.Join(t.TempDir(), machine.LayerName)
	if err := os.WriteFile(layer, mintedLayer(t, "node-1", "node-2"), 0o644); err != nil {
		t.Fatalf("writing the layer: %v", err)
	}

	out := filepath.Join(t.TempDir(), "stick.img")
	if err := Stick(releaseDir, layer, out, consoles, io.Discard); err != nil {
		t.Fatalf("building the stick: %v", err)
	}

	f, err := os.Open(out)
	if err != nil {
		t.Fatalf("opening the stick: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	info, err := f.Stat()
	if err != nil {
		t.Fatalf("reading the size of the stick: %v", err)
	}

	// This is the firmware's path: the partition table names one EFI
	// system partition, and the filesystem lives inside its extent.
	table, err := disks.ReadGPT(f, uint64(info.Size())/disks.SectorSize)
	if err != nil {
		t.Fatalf("reading the partition table: %v", err)
	}
	if len(table.Entries) != 1 {
		t.Fatalf("the stick has %d partitions, want 1", len(table.Entries))
	}
	esp := table.Entries[0]
	if esp.TypeGUID != disks.EFISystemPartition {
		t.Error("the partition type is not EFI system partition, and firmware skips a partition of another type")
	}
	if esp.Name != "liken:install" {
		t.Errorf("the partition name is %q, want liken:install", esp.Name)
	}
	section := disks.NewSection(f, int64(esp.FirstLBA)*disks.SectorSize,
		int64(esp.LastLBA-esp.FirstLBA+1)*disks.SectorSize)
	volume, err := disks.OpenFATVolume(section)
	if err != nil {
		t.Fatalf("opening the FAT volume: %v", err)
	}
	return out, volume
}

func TestStickBootsTheMenu(t *testing.T) {
	_, v := stickFixture(t, nil)

	boot, err := v.ReadFile("EFI/BOOT/BOOTX64.EFI")
	if err != nil || string(boot) != "boot menu program bytes" {
		t.Errorf("BOOTX64.EFI is not the release's systemd-boot, want the same bytes (read error: %v)", err)
	}
	conf, err := v.ReadFile("loader/loader.conf")
	if err != nil {
		t.Fatalf("reading loader.conf: %v", err)
	}
	lines := strings.Split(string(conf), "\n")
	for _, want := range []string{"timeout menu-force", "default hardware-report.conf"} {
		if !slices.Contains(lines, want) {
			t.Errorf("loader.conf is missing %q:\n%s", want, conf)
		}
	}
}

func TestStickOffersOneWipeAndInstallPerMachine(t *testing.T) {
	_, v := stickFixture(t, nil)
	dir, err := v.Find("loader/entries")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := v.Entries(dir.FirstCluster)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name, ".conf") {
			names = append(names, entry.Name)
		}
	}
	slices.Sort(names)
	want := []string{"hardware-report.conf", "node-1-wipe.conf", "node-2-wipe.conf"}
	if !slices.Equal(names, want) {
		t.Errorf("menu entries are %v, want %v", names, want)
	}

	for _, name := range []string{"node-1", "node-2"} {
		install, err := v.ReadFile("loader/entries/" + name + "-wipe.conf")
		if err != nil {
			t.Fatalf("%s has no install entry: %v", name, err)
		}
		lines := strings.Split(string(install), "\n")
		for _, want := range []string{
			"title wipe and install as " + name,
			"sort-key " + name,
			"linux /vmlinuz",
			"initrd /microcode.cpio",
			"initrd /boot.cpio",
			"initrd /deployment.cpio",
			"initrd /payload.cpio",
			"options rootfstype=ramfs rdinit=/liken liken.machine=" + name + " liken.install liken.reinstall liken.attended",
		} {
			if !slices.Contains(lines, want) {
				t.Errorf("%s's install entry is missing %q:\n%s", name, want, install)
			}
		}
	}
}

func TestStickCarriesTheHardwareReportEntry(t *testing.T) {
	_, v := stickFixture(t, nil)

	entry, err := v.ReadFile("loader/entries/hardware-report.conf")
	if err != nil {
		t.Fatalf("the stick has no hardware report entry: %v", err)
	}
	text := string(entry)
	for _, want := range []string{
		"title liken hardware report",
		"initrd /payload.cpio",
		"options rootfstype=ramfs rdinit=/liken liken.report liken.attended",
		"hardware-report.yaml",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the report entry is missing %q:\n%s", want, text)
		}
	}
	// The report describes hardware, not a machine, so it carries no
	// identity.
	if strings.Contains(text, "liken.machine=") {
		t.Errorf("the report entry has liken.machine=, want none:\n%s", text)
	}
	// No sort-key: an entry without one sorts after every machine entry,
	// which all carry sort-keys.
	if strings.Contains(text, "sort-key") {
		t.Errorf("the report entry has a sort-key, want none so that it sorts last:\n%s", text)
	}
}

func TestStickBakesConsoles(t *testing.T) {
	_, v := stickFixture(t, []string{"ttyS0", "tty0"})
	for _, entry := range []string{"node-1-wipe", "node-2-wipe", "hardware-report"} {
		raw, err := v.ReadFile("loader/entries/" + entry + ".conf")
		if err != nil {
			t.Fatalf("reading the entry: %v", err)
		}
		if !strings.Contains(string(raw), "console=ttyS0 console=tty0") {
			t.Errorf("%s lacks console=ttyS0 console=tty0 on its options line, want every -console flag in order:\n%s", entry, raw)
		}
	}
}

func TestStickCarriesTheBootFilesAndPayload(t *testing.T) {
	_, v := stickFixture(t, nil)

	if got, err := v.ReadFile("vmlinuz"); err != nil || string(got) != "kernel bytes" {
		t.Errorf("vmlinuz on the stick is wrong (read error: %v)", err)
	}
	if got, err := v.ReadFile("boot.cpio"); err != nil || string(got) != "boot archive bytes" {
		t.Errorf("boot.cpio on the stick is wrong (read error: %v)", err)
	}
	if got, err := v.ReadFile("microcode.cpio"); err != nil || string(got) != "early microcode bytes" {
		t.Errorf("microcode.cpio on the stick is wrong (read error: %v)", err)
	}

	layer, err := v.ReadFile(machine.LayerName)
	if err != nil {
		t.Fatalf("reading the layer from the stick: %v", err)
	}
	if _, err := machineNames(layer); err != nil {
		t.Errorf("the layer on the stick is not a valid archive: %v", err)
	}

	// The payload is the slot layout: everything the document lists,
	// the document itself, and the layer beside its sidecar file.
	payload, err := v.ReadFile("payload.cpio")
	if err != nil {
		t.Fatalf("reading the payload: %v", err)
	}
	entries, _, err := readCPIO(payload)
	if err != nil {
		t.Fatalf("reading the payload archive: %v", err)
	}
	found := map[string]bool{}
	for _, e := range entries {
		found[e.name] = true
	}
	for _, want := range []string{
		"usr/share/liken/release/release.yaml",
		"usr/share/liken/release/vmlinuz",
		"usr/share/liken/release/liken.sqfs",
		"usr/share/liken/release/boot.cpio",
		"usr/share/liken/release/liken",
		"usr/share/liken/release/systemd-bootx64.efi",
		"usr/share/liken/release/" + machine.LayerName,
		"usr/share/liken/release/" + machine.LayerSidecarName,
	} {
		if !found[want] {
			t.Errorf("the payload has no %s", want)
		}
	}
}

func TestStickRefusesAnIncompleteRelease(t *testing.T) {
	// Report which file is missing so the operator can check the release.
	for _, missing := range []string{"systemd-bootx64.efi", "microcode.cpio", "vmlinuz", "boot.cpio"} {
		files := map[string]string{
			"vmlinuz":             "kernel bytes",
			"liken.sqfs":          "system image bytes",
			"boot.cpio":           "boot archive bytes",
			"microcode.cpio":      "early microcode bytes",
			"liken":               "toolkit bytes",
			"systemd-bootx64.efi": "boot menu program bytes",
		}
		delete(files, missing)
		releaseDir := releaseFixtureWith(t, files)
		layer := filepath.Join(t.TempDir(), machine.LayerName)
		if err := os.WriteFile(layer, mintedLayer(t, "node-1"), 0o644); err != nil {
			t.Fatalf("writing the layer: %v", err)
		}
		err := Stick(releaseDir, layer, filepath.Join(t.TempDir(), "out.img"), nil, io.Discard)
		if err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("the error for a release without %s is %v, want one that names it", missing, err)
		}
	}
}

func TestStickRefusesATamperedRelease(t *testing.T) {
	releaseDir := releaseFixtureWith(t, map[string]string{
		"vmlinuz":             "kernel bytes",
		"liken.sqfs":          "system image bytes",
		"boot.cpio":           "boot archive bytes",
		"microcode.cpio":      "early microcode bytes",
		"liken":               "toolkit bytes",
		"systemd-bootx64.efi": "boot menu program bytes",
	})
	if err := os.WriteFile(filepath.Join(releaseDir, "vmlinuz"), []byte("not the kernel"), 0o644); err != nil {
		t.Fatalf("writing vmlinuz: %v", err)
	}
	layer := filepath.Join(t.TempDir(), machine.LayerName)
	if err := os.WriteFile(layer, mintedLayer(t, "node-1"), 0o644); err != nil {
		t.Fatalf("writing the layer: %v", err)
	}
	if err := Stick(releaseDir, layer, filepath.Join(t.TempDir(), "out.img"), nil, io.Discard); err == nil {
		t.Error("Stick returned no error for an artifact that does not match the release document")
	}
}

func TestStickRefusesBadInputs(t *testing.T) {
	releaseDir := releaseFixtureWith(t, map[string]string{
		"vmlinuz":             "kernel bytes",
		"liken.sqfs":          "system image bytes",
		"boot.cpio":           "boot archive bytes",
		"microcode.cpio":      "early microcode bytes",
		"liken":               "toolkit bytes",
		"systemd-bootx64.efi": "boot menu program bytes",
	})
	goodLayer := filepath.Join(t.TempDir(), machine.LayerName)
	if err := os.WriteFile(goodLayer, mintedLayer(t, "node-1"), 0o644); err != nil {
		t.Fatalf("writing the layer: %v", err)
	}
	emptyLayer := filepath.Join(t.TempDir(), machine.LayerName)
	if err := os.WriteFile(emptyLayer, mintedLayer(t), 0o644); err != nil {
		t.Fatalf("writing the layer: %v", err)
	}

	cases := []struct {
		name       string
		releaseDir string
		layer      string
		out        string
	}{
		{"missing layer", releaseDir, filepath.Join(t.TempDir(), "absent"), filepath.Join(t.TempDir(), "out.img")},
		{"layer with no machines", releaseDir, emptyLayer, filepath.Join(t.TempDir(), "out.img")},
		{"missing release", t.TempDir(), goodLayer, filepath.Join(t.TempDir(), "out.img")},
		{"missing output directory", releaseDir, goodLayer, filepath.Join(t.TempDir(), "no-such-dir", "out.img")},
		{"output is a directory", releaseDir, goodLayer, t.TempDir()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := Stick(c.releaseDir, c.layer, c.out, nil, io.Discard); err == nil {
				t.Error("Stick returned no error for broken inputs")
			}
		})
	}
}

func TestStickSizesToItsContents(t *testing.T) {
	out, _ := stickFixture(t, nil)
	info, err := os.Stat(out)
	if err != nil {
		t.Fatalf("reading the size of the stick: %v", err)
	}
	// The fixtures are tiny, so the FAT32 floor sets the size, and the
	// image stays close to it instead of growing to some fixed guess.
	if info.Size() < 300<<20 || info.Size() > 320<<20 {
		t.Errorf("the image is %d MB, want just past the FAT32 floor", info.Size()>>20)
	}
}
