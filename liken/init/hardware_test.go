package main

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/machine"
)

// stick is an unclaimed QEMU USB disk whose candidate drivers are
// usb_storage and uas.
var stick = machine.UnclaimedDevice{
	Modalias:   "usb:v46F4p0001d0100dc00dsc00dp00ic08isc06ip50in00",
	Bus:        "usb",
	Name:       "QEMU QEMU USB HARDDRIVE",
	Class:      "mass-storage",
	Candidates: []string{"usb_storage", "uas"},
	Message:    "declare usb_storage or uas in spec.modules",
}

// fixtureModuleTree makes the advice read soft dependencies from base
// until the test ends. Without it, the result would depend on the
// modules of the machine that runs the test.
func fixtureModuleTree(t *testing.T, base string) {
	t.Helper()
	old := softdepBase
	softdepBase = base
	t.Cleanup(func() { softdepBase = old })
}

func TestBootReportsUnclaimedDevicesBeforeStartingTheWatches(t *testing.T) {
	tree, _ := fakeFactsMachine(t)
	fixtureModuleTree(t, t.TempDir())
	console := capturedStdout(t, func() {
		publishBootFacts(tree, bootFacts{
			storage:      machine.AllRolesInMemory(),
			blockDevices: []machine.BlockDevice{{Name: "vda", SizeBytes: 8 << 30}},
			unclaimed:    []machine.UnclaimedDevice{stick},
		})
	})
	want := "liken: hardware: unclaimed usb mass-storage device QEMU QEMU USB HARDDRIVE: declare usb_storage or uas in spec.modules\n"
	if console != want {
		t.Errorf("the console shows %q, want %q", console, want)
	}
	facts, err := tree.Read()
	if err != nil {
		t.Fatal(err)
	}
	if got := facts.Hardware.BlockDevices; len(got) != 1 || got[0].Name != "vda" || got[0].SizeBytes != 8<<30 {
		t.Errorf("boot disks are %+v, want vda at 8 GiB", got)
	}
	if got := modaliases(facts.Hardware.Unclaimed); !slices.Equal(got, []string{stick.Modalias}) {
		t.Errorf("boot suggestions are %q, want %q", got, stick.Modalias)
	}
}

// nic is an unclaimed Realtek NIC. Its driver r8169 has a soft
// dependency on realtek, which modules.dep does not record.
var nic = machine.UnclaimedDevice{
	Modalias:   "pci:v000010ECd00008168sv00sd00bc02sc00i00",
	Bus:        "pci",
	Name:       "RTL8111/8168/8411 PCI Express Gigabit Ethernet Controller",
	Class:      "ethernet",
	Candidates: []string{"r8169"},
	Message:    "declare r8169 in spec.modules",
}

func TestTheBootReportNamesTheSoftdepChain(t *testing.T) {
	fixtureModuleTree(t, softdepTree(t, map[string][]byte{
		"kernel/drivers/net/ethernet/realtek/r8169.ko": modinfoBytes("softdep=pre: realtek"),
		"kernel/drivers/net/phy/realtek.ko":            modinfoBytes("license=GPL"),
	}))
	console := capturedStdout(t, func() { reportUnclaimed([]machine.UnclaimedDevice{nic}) })
	want := "liken: hardware: unclaimed pci ethernet device RTL8111/8168/8411 PCI Express Gigabit Ethernet Controller: declare realtek, then r8169 in spec.modules\n"
	if console != want {
		t.Errorf("the console shows %q, want %q", console, want)
	}
}

func TestTheBootReportUsesTheModaliasWhenTheNameIsUnknown(t *testing.T) {
	u := machine.UnclaimedDevice{Modalias: "pci:v00001234d00005678", Bus: "pci"}
	if got := describeUnclaimed(u); got != "pci device pci:v00001234d00005678" {
		t.Errorf("the description is %q, want the PCI modalias", got)
	}
}

func TestListenerStoppedTellsAClosedChannelFromAnOpenOne(t *testing.T) {
	closed := make(chan struct{})
	close(closed)
	pending := make(chan struct{}, 1)
	pending <- struct{}{}
	cases := []struct {
		name    string
		uevents <-chan struct{}
		want    bool
	}{
		{"a closed channel", closed, true},
		{"an open channel with a wake pending", pending, false},
		{"an open, quiet channel", make(chan struct{}), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := listenerStopped(c.uevents); got != c.want {
				t.Errorf("listenerStopped = %v, want %v", got, c.want)
			}
		})
	}
}

// useListener replaces the uevent socket with listen until the test
// ends.
func useListener(t *testing.T, listen func(context.Context) (<-chan struct{}, error)) {
	t.Helper()
	saved := listenForUevents
	t.Cleanup(func() { listenForUevents = saved })
	listenForUevents = listen
}

// closedListener is a uevent listener whose channel is already
// closed.
func closedListener(context.Context) (<-chan struct{}, error) {
	stopped := make(chan struct{})
	close(stopped)
	return stopped, nil
}

// stoppedListener makes every component's uevent listener closedListener.
func stoppedListener(t *testing.T) {
	t.Helper()
	useListener(t, closedListener)
	saved := listenForDiskLinks
	t.Cleanup(func() { listenForDiskLinks = saved })
	listenForDiskLinks = func(ctx context.Context, _ func(hardware.Uevent) bool) (<-chan struct{}, error) {
		return closedListener(ctx)
	}
}

// The disk links watch and the serio watch return errUeventsStopped
// when their listener stops, and do not loop on the closed channel.
func TestTheUeventComponentsEndWhenTheirListenerStops(t *testing.T) {
	cases := []struct {
		name      string
		component func(t *testing.T) func(context.Context) error
	}{
		{"the disk links", func(t *testing.T) func(context.Context) error {
			fakeInitiator(t)
			return watchDiskLinks
		}},
		{"the serial lines", func(t *testing.T) func(context.Context) error {
			return watchSerio(newSerioRegistry(newFakeTTYs(t).open), machine.FactsTree{Dir: t.TempDir()})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeMachine(t)
			stoppedListener(t)
			if err := c.component(t)(t.Context()); !errors.Is(err, errUeventsStopped) {
				t.Errorf("the component returned %v, want errUeventsStopped", err)
			}
		})
	}
}

func modaliases(unclaimed []machine.UnclaimedDevice) []string {
	var aliases []string
	for _, u := range unclaimed {
		aliases = append(aliases, u.Modalias)
	}
	return aliases
}

func TestDiscoverUnclaimedNeedsACatalog(t *testing.T) {
	root := fakeSysfs(t)
	addPCIDevice(t, root, "0000:00:1f.6", "0x020000", nicModalias)
	catalog, _ := fixtureCatalog(t, map[string]string{nicModalias: "r8169"})
	cases := []struct {
		name    string
		catalog *hardware.Catalog
		want    []string
	}{
		{"no catalog", nil, nil},
		{"a catalog", catalog, []string{nicModalias}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := modaliases(discoverUnclaimed(c.catalog)); !slices.Equal(got, c.want) {
				t.Errorf("discoverUnclaimed returned %q, want %q", got, c.want)
			}
		})
	}
}

func TestBootPublishesTheCatalogForTheOperator(t *testing.T) {
	root := fakeSysfs(t)
	addPCIDevice(t, root, "0000:00:1f.6", "0x020000", nicModalias)
	_, base := fixtureCatalog(t, map[string]string{nicModalias: "r8169"})
	fixtureModuleTree(t, base)
	names := pciIDsPath
	pciIDsPath = filepath.Join(base, "pci.ids")
	t.Cleanup(func() { pciIDsPath = names })
	path := filepath.Join(t.TempDir(), "hardware.gz")
	boot := loadHardwareCatalog(path)
	var reader hardware.CatalogReader
	pod, err := reader.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := discoverUnclaimed(pod); len(got) != 1 || !reflect.DeepEqual(got, discoverUnclaimed(boot)) {
		t.Errorf("got driver suggestions %+v, want the boot report for the NIC", got)
	}
}

func TestAWriteFailurePreservesTheBootCatalog(t *testing.T) {
	_, base := fixtureCatalog(t, map[string]string{nicModalias: "r8169"})
	fixtureModuleTree(t, base)
	if loadHardwareCatalog(t.TempDir()) == nil {
		t.Error("lost boot diagnostics after a failed publication")
	}
}

func TestAnIncompleteModuleTreeLeavesNoCatalog(t *testing.T) {
	fixtureModuleTree(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "hardware.gz")
	if loadHardwareCatalog(path) != nil {
		t.Error("loaded a catalog with no indexes")
	}
}
