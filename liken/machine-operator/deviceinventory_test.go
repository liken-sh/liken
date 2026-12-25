package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
	"github.com/liken-sh/liken/liken/metrics"
)

func publishDeviceInventory(r *reader, node *nodeObject, facts *machine.MachineStatus, serio []machine.SerioAttachment, mm *machineMetrics) error {
	devices := readDeviceInventory(draSysfsRoot)
	return devices.publishDeviceInventory(r, node, devices.offered(facts, serio), mm)
}

type inventoryFixture struct {
	client *apiclient.Client
	mm     *machineMetrics
}

func newInventoryFixture(t *testing.T) inventoryFixture {
	t.Helper()
	client, _ := passClients(t, newPassAPI())
	o := metrics.NewOperator(component, machine.Version, []string{machineKind}, watchKinds)
	return inventoryFixture{client, newMachineMetrics(o, &fetcher{})}
}

// Each call starts with a new reader, as a replacement pod would.
func (f inventoryFixture) publish() error {
	node := &nodeObject{}
	node.Metadata.Name, node.Metadata.UID = "node-1", "uid-node-1"
	return publishDeviceInventory(&reader{client: f.client}, node, memoryBacked(), nil, f.mm)
}

func (f inventoryFixture) slice(t *testing.T) *kubernetes.ResourceSlice {
	t.Helper()
	slice := &kubernetes.ResourceSlice{}
	err := f.client.RequestJSON(http.MethodGet, kubernetes.ResourceSlicesPath+"/node-1-liken.sh", nil, slice)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return slice
}

// A file in place of the directory also fails a read as root.
func breakDirectory(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func restoreEmpty(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyACompleteEmptyWalkDeletesTheSlice(t *testing.T) {
	isolatePass(t)
	plugInSoundCard(t, draSysfsRoot)
	f := newInventoryFixture(t)
	if err := f.publish(); err != nil {
		t.Fatal(err)
	}
	before := f.slice(t)
	bus := filepath.Join(draSysfsRoot, "bus/pci/devices")

	breakDirectory(t, bus)
	err := f.publish()
	after := f.slice(t)
	restoreEmpty(t, bus)
	if recovered := f.publish(); recovered != nil {
		t.Fatal(recovered)
	}

	if before == nil || err == nil || !reflect.DeepEqual(before, after) {
		t.Errorf("failed read returned %v and left %v, want an error and the original slice %v", err, after, before)
	}
	if got := f.slice(t); got != nil {
		t.Errorf("the slice after removal is %v, want none", got)
	}
}

func TestAPartialWalkCannotCreateOrReplaceTheSlice(t *testing.T) {
	for _, path := range []string{
		"bus/usb/devices",
		"devices",
		"dev/char",
		"class/misc/kvm/uevent",
		"module/kvm_intel/parameters/nested",
		"bus/pci/devices/0000:00:02.0/modalias",
		"bus/pci/devices/0000:00:02.0/drm/card0/uevent",
		"bus/pci/devices/0000:00:02.0/drm/card0/subsystem",
	} {
		t.Run(path, func(t *testing.T) {
			fixture := newDRAFixture(t)
			fixture.addGPU(t)
			miscDevice(t, draSysfsRoot, "kvm", 232)
			vendorModule(t, draSysfsRoot, "kvm_intel", "Y")
			for _, dir := range []string{"devices", "dev/char"} {
				if err := os.MkdirAll(filepath.Join(draSysfsRoot, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			f := newInventoryFixture(t)
			if err := f.publish(); err != nil {
				t.Fatal(err)
			}
			before := f.slice(t)

			breakDirectory(t, filepath.Join(draSysfsRoot, path))
			err := f.publish()
			after := f.slice(t)
			first := newInventoryFixture(t)
			firstErr := first.publish()

			if before == nil || err == nil || !reflect.DeepEqual(before, after) {
				t.Errorf("partial read returned %v and left %v, want an error and the original slice %v", err, after, before)
			}
			if got := first.slice(t); firstErr == nil || got != nil {
				t.Errorf("first read returned %v and published %v, want an error and no slice", firstErr, got)
			}
		})
	}
}

func TestAnIncompleteDeliveryCannotPrepareAnAllocatedDisk(t *testing.T) {
	fixture := newDRAFixture(t)
	prepared(t, fixture)
	block := filepath.Join(draSysfsRoot, "bus/usb/devices/2-1:1.0/host0/target0:0:0/0:0:0:0/block/sda")
	breakDirectory(t, filepath.Join(block, "subsystem"))
	protecting(t, protectionOf(nil))

	refreshDeviceInventory(draSysfsRoot, nil, machineEvents{})
	if got := specPaths(t, fixture, "claim-1"); !slices.Equal(got, []string{withheldNode}) {
		t.Errorf("CDI nodes = %v, want %s", got, withheldNode)
	}
	if message := prepareStick(t, fixture); !strings.Contains(message, "subsystem") {
		t.Errorf("prepare returned %q, want the unreadable subsystem", message)
	}
}

func TestOnlyAConfirmedUnplugReachesTheSlice(t *testing.T) {
	fixture := newDRAFixture(t)
	fixture.owner = podOwner
	prepared(t, fixture)
	f := newInventoryFixture(t)
	if err := f.publish(); err != nil {
		t.Fatal(err)
	}
	bus := filepath.Join(draSysfsRoot, "bus/usb/devices")
	breakDirectory(t, bus)
	if message := prepareStick(t, fixture); message == "" {
		t.Error("prepare accepted a stale allocation while its bus was unreadable")
	}

	refreshDeviceInventory(draSysfsRoot, nil, machineEvents{})
	if got := unpluggedDevices(); len(got) != 0 {
		t.Errorf("unplugged = %v after a failed read, want none", got)
	}
	restoreEmpty(t, bus)
	refreshDeviceInventory(draSysfsRoot, nil, machineEvents{})
	if err := f.publish(); err != nil {
		t.Fatal(err)
	}
	got := f.slice(t)
	if got == nil || !sameSliceDevices(got.Spec.Devices, taintUnplugged(nil, []string{fixture.allocated})) {
		t.Errorf("slice = %v after unplug, want the stick alone with a NoExecute taint", got)
	}
}

func TestAnOversizedModaliasLeavesTheOtherOffersIntact(t *testing.T) {
	alias := "acpi:" + strings.Repeat("PNP0C0C:", 8)
	devices := inventoryDevices([]hardware.Device{
		{Bus: "platform", Address: "button", Driver: "button", Modalias: alias},
		{Bus: "platform", Address: "keyboard", Driver: "i8042", Modalias: "platform:i8042"},
	}, delivering(hardware.Delivery{Nodes: []hardware.DeliveredNode{{Path: "/dev/input/event0", Subsystem: "input"}}}), noRoles, nil)
	if got := sliceNames(devices); !slices.Equal(got, []string{"platform-button", "platform-keyboard"}) {
		t.Fatalf("devices = %v, want the button and keyboard", got)
	}
	for i, want := range []string{alias[:64], "platform:i8042"} {
		got := devices[i].Attributes["modalias"].String
		if got == nil {
			t.Fatalf("%s has no modalias", devices[i].Name)
		}
		if *got != want {
			t.Errorf("%s has modalias %q, want %q", devices[i].Name, *got, want)
		}
	}
}

func TestAnUnreadableDeviceDoesNotWithholdAnotherClaim(t *testing.T) {
	fixture := newDRAFixture(t)
	fixture.addGPU(t)
	breakDirectory(t, filepath.Join(draSysfsRoot, "bus/pci/devices/0000:00:02.0/drm/card0/uevent"))
	facts := memoryBacked()
	facts.Storage.SystemA = machine.StorageRoleStatus{Backing: machine.BackingPartition, Device: "vda1"}
	protecting(t, protectionOf(facts))

	prepared(t, fixture)

	if got := specPaths(t, fixture, "claim-1"); !slices.Contains(got, "/dev/sda") {
		t.Errorf("CDI nodes = %v, want the spare disk", got)
	}
}

func TestAnUnreadableUSBBusCannotWithholdAGPU(t *testing.T) {
	fixture := newDRAFixture(t)
	fixture.addGPU(t)
	fixture.allocated = gpuName
	breakDirectory(t, filepath.Join(draSysfsRoot, "bus/usb/devices"))

	prepared(t, fixture)
	refreshDeviceInventory(draSysfsRoot, nil, machineEvents{})
	if got := specPaths(t, fixture, "claim-1"); !slices.Equal(got, []string{"/dev/dri/renderD128"}) {
		t.Errorf("GPU nodes = %v, want the render node", got)
	}
}
