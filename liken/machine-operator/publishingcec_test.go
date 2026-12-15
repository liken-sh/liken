package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/liken-sh/liken/liken/kubernetes"
)

const gpuName = "pci-0000-00-02-0"

func gpuDirectory() string {
	return filepath.Join(draSysfsRoot, "bus/pci/devices/0000:00:02.0")
}

// The kernel numbers rc devices independently of CEC adapters. The
// input and adapter share a PCI parent, but neither owns the other.
func attachDisplayPortCEC(t *testing.T) {
	t.Helper()
	gpu := gpuDirectory()
	addGPUNode(t, filepath.Join(gpu, "cec0"), "cec", "cec0")
	rc := filepath.Join(gpu, "rc", "rc3")
	input := filepath.Join(rc, "input6")
	addGPUNode(t, filepath.Join(input, "event5"), "input", "input/event5")
	if err := os.Symlink(filepath.Join(draSysfsRoot, "class", "rc"), filepath.Join(rc, "subsystem")); err != nil {
		t.Fatal(err)
	}
	setInputBus(t, input, "001e")
}

func setInputBus(t *testing.T, input, bus string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(input, "id"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "id", "bustype"), []byte(bus+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sliceAfterPublication(t *testing.T, f inventoryFixture) []kubernetes.SliceDevice {
	t.Helper()
	if err := f.publish(); err != nil {
		t.Fatal(err)
	}
	slice := f.slice(t)
	if slice == nil {
		t.Fatal("no ResourceSlice after publication")
	}
	return slice.Spec.Devices
}

func detachDisplayPortCEC(t *testing.T) {
	t.Helper()
	for _, dir := range []string{"cec0", "rc"} {
		if err := os.RemoveAll(filepath.Join(gpuDirectory(), dir)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDisplayPortCECKeepsTheRenderDisplayAndWireOffers(t *testing.T) {
	fixture := newDRAFixture(t)
	fixture.addGPU(t)
	addGPUNode(t, filepath.Join(gpuDirectory(), "drm_dp_aux0"), "drm_dp_aux_dev", "drm_dp_aux0")
	f := newInventoryFixture(t)
	before := sliceAfterPublication(t, f)

	attachDisplayPortCEC(t)
	during := sliceAfterPublication(t, f)
	index := slices.IndexFunc(during, func(d kubernetes.SliceDevice) bool { return d.Name == gpuName+"-cec" })
	if index < 0 {
		t.Fatalf("got devices %+v, want a CEC companion", during)
	}
	cec := during[index]
	if cec.AllowMultipleAllocations != nil || stringAttribute(cec, "subsystem") != "cec" {
		t.Errorf("got CEC offer %+v, want an exclusive device with subsystem cec", cec)
	}
	if !sameSliceDevices(slices.Delete(during, index, index+1), before) {
		t.Error("adding DisplayPort CEC changed other offers")
	}

	detachDisplayPortCEC(t)
	if after := sliceAfterPublication(t, f); !sameSliceDevices(after, before) {
		t.Errorf("got devices %+v, want the offers from before the adapter attached", after)
	}
}

func TestDisplayPortCECOnlyDeliversItsInputWithItsAdapter(t *testing.T) {
	for _, tc := range []struct {
		suffix string
		nodes  []string
	}{
		{"-cec", []string{"/dev/cec0", "/dev/input/event5"}},
		{"", []string{"/dev/dri/renderD128"}},
		{"-display", []string{"/dev/dri/card0"}},
		{"-i2c-dev", []string{"/dev/i2c-0"}},
	} {
		t.Run(gpuName+tc.suffix, func(t *testing.T) {
			fixture := newDRAFixture(t)
			fixture.addGPU(t)
			attachDisplayPortCEC(t)
			fixture.allocated = gpuName + tc.suffix
			prepared(t, fixture)
			if got := specPaths(t, fixture, "claim-1"); !slices.Equal(got, tc.nodes) {
				t.Errorf("got CDI paths %q, want %q", got, tc.nodes)
			}
		})
	}
}

func TestDisplayPortCECCannotClaimAnUnknownInput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		modify func(*testing.T)
	}{
		{"another input", func(t *testing.T) {
			addGPUNode(t, filepath.Join(gpuDirectory(), "input8", "event9"), "input", "input/event9")
		}},
		{"another remote", func(t *testing.T) { setInputBus(t, filepath.Join(gpuDirectory(), "rc/rc3/input6"), "0003") }},
		{"no adapter", func(t *testing.T) {
			if err := os.RemoveAll(filepath.Join(gpuDirectory(), "cec0")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newDRAFixture(t)
			fixture.addGPU(t)
			attachDisplayPortCEC(t)
			tc.modify(t)
			devices := sliceAfterPublication(t, newInventoryFixture(t))
			gpu := slices.DeleteFunc(devices, func(d kubernetes.SliceDevice) bool { return stringAttribute(d, "address") != "0000:00:02.0" })
			if len(gpu) != 1 || gpu[0].Name != gpuName || gpu[0].AllowMultipleAllocations != nil || stringAttribute(gpu[0], "subsystem") != "" {
				t.Errorf("got %+v, want one exclusive GPU", gpu)
			}
		})
	}
}

func TestRemovingDisplayPortCECStopsDeliveryToAnExistingClaim(t *testing.T) {
	fixture := newDRAFixture(t)
	fixture.addGPU(t)
	attachDisplayPortCEC(t)
	fixture.allocated = gpuName + "-cec"
	prepared(t, fixture)
	detachDisplayPortCEC(t)

	refreshDeviceInventory(draSysfsRoot, nil, machineEvents{})
	if got := specPaths(t, fixture, "claim-1"); !slices.Equal(got, []string{deviceAbsentNode}) {
		t.Errorf("got CDI paths %q after unplug, want only the absent device", got)
	}
}

// An older allocation of the whole GPU still names the primary.
// Refresh limits future containers to the render node. Only the
// scheduler can replace the exclusive allocation with a shared one.
func TestAWholeGPUAllocationRefreshesToRenderOnly(t *testing.T) {
	fixture := newDRAFixture(t)
	fixture.addGPU(t)
	attachDisplayPortCEC(t)
	old := cdiDevice{
		Name:           "claim-1-" + gpuName,
		ContainerEdits: cdiEdits{DeviceNodes: deviceNodes([]string{"/dev/dri/card0", "/dev/dri/renderD128", "/dev/cec0", "/dev/input/event5"})},
	}
	if err := writeCDISpec("claim-1", []cdiDevice{old}); err != nil {
		t.Fatal(err)
	}
	refreshDeviceInventory(draSysfsRoot, nil, machineEvents{})
	if got := specPaths(t, fixture, "claim-1"); !slices.Equal(got, []string{"/dev/dri/renderD128"}) {
		t.Errorf("got CDI paths %q for the primary, want only the render node", got)
	}
}

func TestDisplayPortCECDoesNotNeedARemote(t *testing.T) {
	fixture := newDRAFixture(t)
	fixture.addGPU(t)
	addGPUNode(t, filepath.Join(gpuDirectory(), "cec0"), "cec", "cec0")
	fixture.allocated = gpuName + "-cec"
	prepared(t, fixture)
	if got := specPaths(t, fixture, "claim-1"); !slices.Equal(got, []string{"/dev/cec0"}) {
		t.Errorf("got CDI paths %q without a remote, want only the adapter", got)
	}
}
