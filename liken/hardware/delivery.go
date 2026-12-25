package hardware

// This file finds what claiming a device would hand over.
//
// Delivering hardware to a workload means giving it device nodes:
// the /dev entries that a container can receive without any
// privilege. Sysfs records exactly which descendants of a device
// have nodes. Any directory that holds a `dev` file is one of these
// descendants, and its uevent file publishes the node's path under
// /dev as DEVNAME. So the question "what would claiming this device
// deliver" is answered by a subtree walk. A device whose subtree
// delivers nothing, such as a NIC or a bare controller, is not
// claimable inventory, even though the hardware is real.
//
// The walk stops at nested bus devices. Sysfs nests the physical
// topology: a USB controller's directory contains the hubs, which
// contain the devices, which contain the interfaces. Without this
// limit, every device node on the bus would count toward the
// controller that hosts it. Each PCI and USB device gets its own
// inventory decision. For this reason, a walk claims only the nodes
// between this device and the next bus device below it.
//
// The walk stops at a bluetooth device as well. Sysfs puts the HID
// device of a connected peripheral under the adapter's own USB
// interface, so the nodes below a bluetooth device are the
// peripherals' nodes. They come and go as people turn controllers and
// headsets on, and the air is not a bus this walk can descend to give
// each peripheral its own inventory decision.
//
// One node comes from above the walk instead of below it. A USB
// interface's driver publishes its own nodes, but the device that the
// interface belongs to also has a usbfs node, and that is the node
// every libusb program opens. The walk reports it beside the subtree's
// nodes, because both belong to the same claim.
//
// One more node can belong to a claim from outside any subtree. The
// kernel registers a misc device such as /dev/uhid under no bus
// device, so the walk cannot reach it, and MiscNode below reads the
// misc class directly. The publish policy decides which claim
// receives such a node.
//
// One set of nodes comes from no walk at all. The kernel fixes the
// numbers of the first 32 input event nodes, and a node in that range
// exists only while a device is registered at that minor. EvdevNodes
// below lists the whole range from those numbers, so a claim can hold a
// node for a minor that a peripheral registers after the claim was
// prepared.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// DeliveredNode is one /dev entry a claim on a device would inject.
// The subsystem is the kernel's category for the node, and the
// category decides how the node behaves when two processes open it.
// Block carries the sysfs base name when the node is a block device,
// because the platform test matches storage roles by that name.
type DeliveredNode struct {
	Path      string
	Subsystem string
	Block     string
	CECInput  bool
}

// Delivery is the report that the walk produces: every device node
// that a claim on this device would inject, each paired with its
// kernel subsystem. The publish policy groups these nodes by
// subsystem, so the pairing is the record, and the flat views below
// derive from it.
//
// BusNode is the node that carries transfers to the whole device on
// its bus, rather than to one driver's interface: on USB, the usbfs
// node. It is not part of Nodes because it is not one of the kinds
// the policy sorts by. If it were among them, the policy could
// deliver it with a companion device, and a claim on one wire would
// reach the whole device.
type Delivery struct {
	Nodes   []DeliveredNode
	BusNode string
}

// DevNodes lists the /dev paths in walk order.
func (d Delivery) DevNodes() []string {
	var paths []string
	for _, n := range d.Nodes {
		paths = append(paths, n.Path)
	}
	return paths
}

// Blocks lists the block-device base names among the nodes. The
// platform test checks these against the storage roles' partitions.
func (d Delivery) Blocks() []string {
	var blocks []string
	for _, n := range d.Nodes {
		if n.Block != "" {
			blocks = append(blocks, n.Block)
		}
	}
	return blocks
}

// Subsystems names each kind of node the delivery holds, once,
// sorted, so the same hardware always reports the same list.
func (d Delivery) Subsystems() []string {
	var kinds []string
	for _, n := range d.Nodes {
		if n.Subsystem != "" && !slices.Contains(kinds, n.Subsystem) {
			kinds = append(kinds, n.Subsystem)
		}
	}
	slices.Sort(kinds)
	return kinds
}

// InspectDelivery walks one device's sysfs subtree and finds its
// device nodes. If the device is missing, InspectDelivery reports an
// empty delivery. Hardware can unplug between a discovery walk and
// this one, and an empty result is correct for hardware that is no
// longer there.
func InspectDelivery(sysRoot string, d Device) Delivery {
	if parent, _, iface := strings.Cut(d.Address, ":"); d.Bus == "usb" && iface {
		dir := filepath.Join(sysRoot, "bus", "usb", "devices", parent)
		var walk sysfsWalk
		d.BusNumber, d.DeviceNumber = walk.number(dir, "busnum"), walk.number(dir, "devnum")
	}
	delivery, _ := ReadDelivery(sysRoot, d)
	return delivery
}

// ReadDelivery reads the nodes for a device observed by ReadBuses.
// If it disappeared since then, retry the whole walk. Neither its
// absence nor a partial set of nodes is reliable enough for a claim.
func ReadDelivery(sysRoot string, d Device) (Delivery, error) {
	root := filepath.Join(sysRoot, "bus", d.Bus, "devices", d.Address)
	// The bus entry is a symlink into the devices tree. The walk
	// needs the real directory, so that its children are also real
	// directories.
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Delivery{}, err
	}
	nodes, err := readSubtree(resolved)
	if err != nil {
		return Delivery{}, err
	}
	return Delivery{Nodes: nodes, BusNode: usbfsNode(d)}, nil
}

// SubtreeNodes walks one sysfs directory and returns the device nodes
// under it, in walk order, stopping at the boundaries isSubtreeBoundary
// names. The directory must be a real directory, not a symlink to one,
// so that its children are real directories too. A directory that
// does not exist has no nodes.
func SubtreeNodes(dir string) []DeliveredNode {
	nodes, _ := readSubtree(dir)
	return nodes
}

func readSubtree(dir string) ([]DeliveredNode, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	var delivery Delivery
	if err := delivery.walk(dir, dir); err != nil {
		return nil, err
	}
	return delivery.Nodes, nil
}

func (d *Delivery) walk(root, path string) error {
	var walk sysfsWalk
	subsystem := walk.link(path, "subsystem")
	if walk.err != nil {
		return walk.err
	}
	if path != root && isSubtreeBoundary(subsystem) {
		return nil
	}

	// ReadDir sorts the children and tells us which are directories.
	// Most entries are attributes that need no path or system call.
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	// A partition without its dev file could leave the whole disk
	// visible while hiding the partition that protects it. A listed
	// dev that vanishes also makes the delivery incomplete.
	if subsystem == "block" || slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == "dev" }) {
		if err := d.addNode(root, path, subsystem); err != nil {
			return err
		}
	}
	for _, e := range entries {
		if e.IsDir() {
			if err := d.walk(root, filepath.Join(path, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Delivery) addNode(root, path, subsystem string) error {
	info, err := os.Stat(filepath.Join(path, "dev"))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || subsystem == "" {
		return fmt.Errorf("%s needs a dev file and a subsystem link", path)
	}
	devname, err := ueventDevName(path)
	if err != nil {
		return err
	}
	node := DeliveredNode{Path: "/dev/" + devname, Subsystem: subsystem}
	var walk sysfsWalk
	if node.Subsystem == "tty" && walk.attr(path, "type") == "0" {
		// The serial core registers a tty for every port it
		// reserves, whether or not a UART answers there. The 8250
		// driver reserves 32 at boot, and a port with no UART
		// reports type 0, PORT_UNKNOWN. Its node opens and then
		// fails every read and write, so it delivers nothing.
		return nil
	}
	if node.Subsystem == "block" {
		node.Block = filepath.Base(path)
	}
	if node.Subsystem == "input" {
		// cec_register_adapter gives rc and the adapter a common
		// parent. Their numbers are independent. The input bus
		// identifies BUS_CEC (linux/input.h) even when another
		// remote also has an rc directory under that parent.
		input := filepath.Dir(path)
		remote := filepath.Dir(input)
		node.CECInput = filepath.Dir(remote) == filepath.Join(root, "rc") &&
			walk.link(remote, "subsystem") == "rc" && walk.attr(input, "id/bustype") == "001e"
	}
	if walk.err != nil {
		return walk.err
	}
	d.Nodes = append(d.Nodes, node)
	return nil
}

// usbfsNode reports the usbfs node of the USB device that an
// interface belongs to. usbfs gives every USB device one character
// node, /dev/bus/usb/<busnum>/<devnum>, with three digits in each
// number, and that node carries raw transfers to any endpoint of the
// device. A userspace driver built on libusb reads sysfs to enumerate
// the hardware, which needs no privilege, and then opens this node to
// talk to it. The nodes a kernel driver registers carry that driver's
// own protocol, so hidraw or a tty cannot take its place, and a
// libusb program in a container without it enumerates the device and
// then fails to open it.
//
// The walk adds this node only for an interface. Leaf drivers bind
// interfaces, usbfs names the usb_device above them, and the walk
// already reports that node for the usb_device itself.
//
// Keep the bus number and device number together with the device
// identity the pass read. A replug can change them between walks.
func usbfsNode(d Device) string {
	if d.Bus != "usb" || !strings.Contains(d.Address, ":") || d.BusNumber == 0 || d.DeviceNumber == 0 {
		return ""
	}
	return fmt.Sprintf("/dev/bus/usb/%03d/%03d", d.BusNumber, d.DeviceNumber)
}

// MiscNode reports the /dev node of a named misc device, or nothing
// while the module that registers the device is not loaded. The
// kernel lists every misc device under /sys/class/misc, where its
// uevent file publishes the node's path as DEVNAME, the same way a
// subtree's entries do, and devtmpfs creates the node the moment the
// class entry appears.
func MiscNode(sysRoot, name string) string {
	node, _ := ReadMiscNode(sysRoot, name)
	return node
}

// ReadMiscNode distinguishes an absent module from an unreadable node.
func ReadMiscNode(sysRoot, name string) (string, error) {
	return ReadClassNode(sysRoot, "misc", name)
}

// ReadClassNode is ReadMiscNode for a node of any device class, such as
// the sound class's seq, which belongs to no card.
func ReadClassNode(sysRoot, class, name string) (string, error) {
	dir := filepath.Join(sysRoot, "class", class, name)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	devname, err := ueventDevName(dir)
	if err != nil {
		return "", err
	}
	return "/dev/" + devname, nil
}

// The kernel's numbering for the input subsystem's legacy event
// nodes: character major 13, one minor for each of the first 32
// event devices, counting up from 64.
const (
	evdevMajor     = 13
	evdevMinorBase = 64
	evdevMinors    = 32
)

// EvdevNodes lists the 32 legacy input event nodes by the numbers the
// kernel fixes for them, with no sysfs entry behind them. A peripheral
// that connects over the air registers its node after a claim is
// prepared, and the container runtime injects a node only when the
// container starts. A claim that carries the whole range holds a node
// for every minor the kernel may use later, so a program in the
// container opens the device the moment it appears.
func EvdevNodes() []DeliveredNode {
	nodes := make([]DeliveredNode, 0, evdevMinors)
	for i := range evdevMinors {
		nodes = append(nodes, DeliveredNode{
			Path:      fmt.Sprintf("/dev/input/event%d", i),
			Subsystem: "input",
		})
	}
	return nodes
}

// EvdevNumbers reports the character device numbers of a legacy input
// event node, and answers only for the first 32. Above that range the
// kernel allocates the minor when the device registers, so no fixed
// number exists to state before the node exists.
func EvdevNumbers(path string) (major, minor int, ok bool) {
	digits, found := strings.CutPrefix(path, "/dev/input/event")
	if !found {
		return 0, 0, false
	}
	index, err := strconv.Atoi(digits)
	if err != nil || index < 0 || index >= evdevMinors || strconv.Itoa(index) != digits {
		return 0, 0, false
	}
	return evdevMajor, evdevMinorBase + index, true
}

// isSubtreeBoundary reports whether a sysfs directory ends the walk.
//
// A PCI or USB device is the boundary because another inventory
// decision begins there: the device below gets its own entry in the
// slice, and its nodes go with that entry.
//
// A bluetooth device is the boundary for a different reason. The
// nodes below it belong to the peripherals that are connected to the
// radio right now, not to the radio. A game controller's HID device
// lands under the adapter's own USB interface, so without this
// boundary a claim on the adapter receives the input and hidraw nodes
// of every controller a person turns on. The peripherals reach the
// radio over the air, which is not a bus this walk can descend, and
// they connect and disconnect while a pod holds the adapter.
func isSubtreeBoundary(subsystem string) bool {
	switch subsystem {
	case "pci", "usb", "bluetooth":
		return true
	}
	return false
}

// ueventDevName extracts DEVNAME from a device's uevent file.
// DEVNAME is the node's path relative to /dev, and devtmpfs mirrors
// this path exactly.
func ueventDevName(path string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(path, "uevent"))
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(raw)) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "DEVNAME="); ok && name != "" {
			return name, nil
		}
	}
	return "", fmt.Errorf("%s/uevent has no DEVNAME", path)
}
