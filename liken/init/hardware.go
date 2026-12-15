package main

// Init reports unclaimed devices at boot, before k3s starts. It
// publishes the module catalog so machine-operator can match drivers
// to the devices it finds in sysfs, including devices added later.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/machine"
)

// sysfsRoot and pciIDsPath are variables so that tests can point them
// at a fake tree. Without the hwdata PCI ID database at pciIDsPath, a
// device shows its numeric IDs and no name.
var (
	sysfsRoot  = "/sys"
	pciIDsPath = "/usr/share/hwdata/pci.ids"
)

// loadHardwareCatalog loads the module alias table and the PCI ID
// database once per boot. When the load fails, it returns nil. The
// machine still boots, but it does not report unclaimed devices.
func loadHardwareCatalog(path string) *hardware.Catalog {
	catalog, err := hardware.LoadCatalog(moduleBase(), pciIDsPath)
	if err != nil {
		fmt.Printf("liken: hardware: unclaimed devices will not be reported: loading the hardware catalog: %v\n", err)
		return nil
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		err = catalog.Write(path, kernelRelease())
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "liken: publishing the hardware catalog: %v\n", err)
	}
	return catalog
}

// discoverUnclaimed walks sysfs once and returns the devices that no
// driver is bound to. It returns nil when catalog is nil. A serial-line
// adapter counts as unclaimed until a spec.serio entry declares it
// (hardware/unclaimedserio.go).
func discoverUnclaimed(catalog *hardware.Catalog) []machine.UnclaimedDevice {
	if catalog == nil {
		return nil
	}
	return catalog.Discover(sysfsRoot, serioAttachments.declaredEntries())
}

func reportUnclaimed(devices []machine.UnclaimedDevice) {
	base := moduleBase()
	for _, u := range devices {
		fmt.Printf("liken: hardware: unclaimed %s: %s\n", describeUnclaimed(u), unclaimedAdvice(base, u))
	}
}

func describeUnclaimed(u machine.UnclaimedDevice) string {
	description := u.Bus
	if u.Class != "" {
		description += " " + u.Class
	}
	return description + " device " + nameOrModalias(u)
}

// softdepBase is the module tree that unclaimedAdvice reads soft
// dependencies from. When it is empty, the tree of the running kernel
// is used. Tests set it to a fixture tree.
var softdepBase = ""

func moduleBase() string {
	if softdepBase != "" {
		return softdepBase
	}
	return filepath.Join("/lib/modules", kernelRelease())
}

// unclaimedAdvice returns the console advice for one unclaimed device.
// A candidate driver can have a soft dependency, a module that must
// load before it, such as realtek before r8169. modules.dep does not
// record soft dependencies, so a person who declares only r8169 gets a
// driver that does not work. So the advice lists each candidate with
// its soft dependencies in load order: "declare realtek, then r8169 in
// spec.modules". When no candidate has a soft dependency, including a
// device with no candidates, it returns the catalog's message.
func unclaimedAdvice(base string, u machine.UnclaimedDevice) string {
	expanded := false
	choices := make([]string, 0, len(u.Candidates))
	for _, candidate := range u.Candidates {
		chain := softdepChain(base, candidate)
		if len(chain) == 1 {
			choices = append(choices, candidate)
			continue
		}
		expanded = true
		choices = append(choices, strings.Join(chain[:len(chain)-1], ", ")+", then "+chain[len(chain)-1])
	}
	if !expanded {
		return u.Message
	}
	return "declare " + strings.Join(choices, " or ") + " in spec.modules"
}

func nameOrModalias(u machine.UnclaimedDevice) string {
	if u.Name != "" {
		return u.Name
	}
	return u.Modalias
}

// listenForUevents is a variable so that a test can supply a listener
// that it stops or wakes.
var listenForUevents = hardware.ListenForUevents

// errUeventsStopped is what a component returns when its uevent
// listener stops. The machine plane starts the component again, and
// the new run walks once before it waits, so it reports a change made
// while no listener was open.
var errUeventsStopped = errors.New("the uevent listener stopped")
