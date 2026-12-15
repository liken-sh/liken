package hardware

// This file implements the sysfs walk. It reads the kernel's device
// tree the way udev's coldplug replay does, but only to observe, not
// to act.
//
// Sysfs is the kernel's live model of the hardware, with one
// directory per device, exported at /sys. Two facts about each
// device answer this package's whole question. The modalias file
// holds the device's identity fingerprint. The driver symlink exists
// exactly when a driver has bound the device. When the fingerprint
// is present and the symlink is absent, the device is undriven, and
// this is the raw material for the unclaimed report.
//
// The walk covers the pci and usb buses only. These are the buses
// where hardware arrives, either soldered to the board or plugged
// in at runtime, and where a missing module is a problem for the
// operator to fix. The other buses that sysfs shows are either
// devices built into the kernel itself (platform, acpi, and their
// many firmware-described stubs, most of which have no driver by
// design) or children of devices that the pci and usb buses already
// cover. Walking these other buses would report information that no
// change to spec.modules could act on. The device inventory asks a
// wider question, and inventory.go answers it from the nodes instead
// of the buses.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Device is one bus device as sysfs presents it. It holds the
// device's fingerprint, the name of its driver (empty when it has
// none), and its identity in words. Every consumer gathers this data
// here — the unclaimed report, a console line, a ResourceSlice — so
// that each one describes hardware the same way.
//
// Address is the device's sysfs directory name: a PCI
// domain:bus:device.function or a USB port path. This name stays
// stable for as long as the hardware stays in place. PCI addresses
// are fixed by the board, and a USB path names the physical port
// chain, not the order in which devices were plugged in. This
// stability is what makes Address usable as a device name in a
// ResourceSlice.
//
// Serial is the identity that the hardware itself carries, when it
// carries one. USB devices often carry a serial number; PCI
// functions rarely do. Serial lets a claim pin one physical unit,
// rather than any unit of the same model.
//
// Vendor and Product are the numeric identity underneath Name: bare
// lowercase hex, without the 0x prefix. The struct keeps both forms
// because selectors match on numbers, while people read words.
//
// Class and ClassCode are the same fact at two depths. Class is the
// base class in one word, which is what a person reads. ClassCode is
// what the bus published, with no detail removed: six hex digits on
// PCI (base class, subclass, and programming interface) and two on
// USB (the interface class). The full code is what tells a VGA
// controller from a 3D one, and neither the kernel nor a database is
// needed to read it, so liken publishes it rather than growing a
// table of its own for every distinction a selector might need.
//
// BusNumber and DeviceNumber are a USB device's busnum and devnum,
// and an interface carries its device's. Together they name the
// device's usbfs node, /dev/bus/usb/<bus>/<device>, which a firmware
// loader such as fxload opens. The kernel gives a device a new devnum
// each time it enumerates, so the pair also tells one appearance of
// a device in a port from the next. Both are zero on PCI, and the
// kernel numbers USB buses and devices from one, so zero means
// absent.
type Device struct {
	Bus       string
	Address   string
	Modalias  string
	Driver    string
	Name      string
	Class     string
	ClassCode string
	Serial    string
	Vendor    string
	Product   string

	BusNumber    int
	DeviceNumber int
}

// Buses is one observation of PCI functions and USB interfaces.
// Devices feeds Catalog.Unclaimed. Inventory adds the whole USB
// devices from the same walk, then devices built into the board.
type Buses struct {
	Devices []Device
	usb     []Device
}

// DiscoverDevices returns the devices that boot diagnostics could
// read. A caller that acts on absence needs ReadBuses instead.
func DiscoverDevices(sysRoot string, naming *PCIIDs) []Device {
	buses := discoverBuses(sysRoot, naming)
	return buses.Devices
}

func discoverBuses(sysRoot string, naming *PCIIDs) Buses {
	var walk sysfsWalk
	pci := walk.pciDevices(sysRoot, naming)
	interfaces, whole := walk.usbDevices(sysRoot)
	return Buses{Devices: append(pci, interfaces...), usb: whole}
}

// ReadBuses reports a partial walk as an error. Only a complete bus
// contributes devices. A claim on a PCI device can still be prepared
// while USB enumeration is incomplete, and vice versa.
func ReadBuses(sysRoot string, naming *PCIIDs) (Buses, error) {
	root := filepath.Join(sysRoot, "bus")
	if info, err := os.Stat(root); err != nil {
		return Buses{}, err
	} else if !info.IsDir() {
		return Buses{}, fmt.Errorf("%s is not a directory", root)
	}
	var pci, usb sysfsWalk
	var buses Buses
	if devices := pci.pciDevices(sysRoot, naming); pci.err == nil {
		buses.Devices = devices
	}
	if interfaces, whole := usb.usbDevices(sysRoot); usb.err == nil {
		buses.Devices = append(buses.Devices, interfaces...)
		buses.usb = whole
	}
	return buses, errors.Join(pci.err, usb.err)
}

// A kernel can omit a bus. A bus that does exist must list its
// devices, even when it has none.
func (w *sysfsWalk) busDevices(root, bus string) []Device {
	dir := filepath.Join(root, "bus", bus)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(dir, "devices"))
	if err != nil {
		w.fail(err)
		return nil
	}
	var devices []Device
	for _, entry := range entries {
		path := filepath.Join(dir, "devices", entry.Name())
		if _, err := os.Stat(path); err != nil {
			w.fail(err)
			continue
		}
		d := Device{Bus: bus, Address: entry.Name(), Modalias: w.attr(path, "modalias"), Driver: w.link(path, "driver")}
		if d.Modalias == "" && (bus == "pci" || strings.Contains(d.Address, ":")) {
			w.fail(fmt.Errorf("%s has no modalias", path))
			continue
		}
		devices = append(devices, d)
	}
	return devices
}

func (w *sysfsWalk) pciDevices(root string, naming *PCIIDs) []Device {
	devices := w.busDevices(root, "pci")
	for i := range devices {
		d := &devices[i]
		path := filepath.Join(root, "bus", "pci", "devices", d.Address)
		d.Vendor = strings.TrimPrefix(w.attr(path, "vendor"), "0x")
		d.Product = strings.TrimPrefix(w.attr(path, "device"), "0x")
		d.Name = pciName(d.Vendor, d.Product, naming)
		class := w.attr(path, "class")
		d.Class, d.ClassCode = pciClassWord(class), classCode(class)
	}
	return devices
}

func (w *sysfsWalk) usbDevices(root string) (devices, whole []Device) {
	parents := map[string]Device{}
	for _, d := range w.busDevices(root, "usb") {
		path := filepath.Join(root, "bus", "usb", "devices", d.Address)
		if !strings.Contains(d.Address, ":") {
			d.Name = strings.TrimSpace(w.attr(path, "manufacturer") + " " + w.attr(path, "product"))
			d.Vendor = w.attr(path, "idVendor")
			d.Product = w.attr(path, "idProduct")
			d.Serial = w.attr(path, "serial")
			d.BusNumber = w.number(path, "busnum")
			d.DeviceNumber = w.number(path, "devnum")
			if d.BusNumber == 0 || d.DeviceNumber == 0 {
				w.fail(fmt.Errorf("%s needs both busnum and devnum", path))
			}
			parents[d.Address] = d
			if d.Modalias == "" {
				whole = append(whole, d)
				continue
			}
		}
		class := w.attr(path, "bInterfaceClass")
		d.Class, d.ClassCode = usbClassWord(class), classCode(class)
		devices = append(devices, d)
	}
	// An interface borrows its unit's identity. A root hub named
	// usb1 sorts after its interface 1-0:1.0 in the bus directory.
	for i := range devices {
		d := &devices[i]
		parent, _, iface := strings.Cut(d.Address, ":")
		if !iface {
			continue
		}
		if number, hub := strings.CutSuffix(parent, "-0"); hub {
			parent = "usb" + number
		}
		unit, ok := parents[parent]
		if !ok {
			w.fail(fmt.Errorf("USB interface %s has no parent %s", d.Address, parent))
			continue
		}
		d.Name, d.Vendor, d.Product, d.Serial = unit.Name, unit.Vendor, unit.Product, unit.Serial
		d.BusNumber, d.DeviceNumber = unit.BusNumber, unit.DeviceNumber
	}
	return devices, whole
}

// sysfsWalk remembers the first failed read. A missing optional
// attribute or link is normal. A failed read of one cannot establish
// that a device has no serial number, or that its driver unbound.
type sysfsWalk struct{ err error }

func (w *sysfsWalk) fail(err error) {
	if w.err == nil {
		w.err = err
	}
}

func (w *sysfsWalk) entries(path string) []os.DirEntry {
	entries, err := os.ReadDir(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.fail(err)
	}
	return entries
}

func (w *sysfsWalk) link(path, name string) string {
	target, err := os.Readlink(filepath.Join(path, name))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			w.fail(err)
		}
		return ""
	}
	return filepath.Base(target)
}

func (w *sysfsWalk) attr(path, name string) string {
	raw, err := os.ReadFile(filepath.Join(path, name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.fail(err)
	}
	return strings.TrimSpace(string(raw))
}

func (w *sysfsWalk) number(path, name string) int {
	value := w.attr(path, name)
	if value == "" {
		return 0
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		w.fail(fmt.Errorf("%s has invalid %s %q", path, name, value))
	}
	return n
}

// pciName names a PCI device from the pci.ids database, when one is
// loaded. Otherwise, it falls back to the bare vendor:device hex.
// This fallback is numeric, but it is still enough to search by.
func pciName(vendor, device string, naming *PCIIDs) string {
	if vendor == "" {
		return ""
	}
	if naming != nil {
		if name := naming.Name(vendor, device); name != "" {
			return name
		}
	}
	return fmt.Sprintf("%s:%s", vendor, device)
}
