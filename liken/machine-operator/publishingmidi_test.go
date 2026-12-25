package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"

	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/kubernetes"
)

// usbCard is a USB sound card, with the kernel's names for its nodes.
type usbCard struct {
	port, iface     string
	vendor, product string
	devnum, index   int
	nodes           []string
}

// The two cards have the layout that sysfs shows for the real hardware:
// a mixer with audio and MIDI, and a keyboard with only MIDI.
var (
	mixer = usbCard{port: "1-4", iface: "1.0", vendor: "1397", product: "00d4", devnum: 7, index: 1,
		nodes: []string{"controlC1", "pcmC1D0p", "pcmC1D0c", "midiC1D0"}}
	keyboard = usbCard{port: "1-6", iface: "1.1", vendor: "09e8", product: "0049", devnum: 8, index: 2,
		nodes: []string{"controlC2", "midiC2D0"}}
)

func writeSysfs(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func linkSysfs(t *testing.T, link, target string) {
	t.Helper()
	for _, dir := range []string{target, filepath.Dir(link)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// soundNode writes one ALSA node. minor is any number that no other
// node of the test has.
func soundNode(t *testing.T, dir, name string, minor int) {
	t.Helper()
	writeSysfs(t, dir, map[string]string{"dev": fmt.Sprintf("116:%d", minor), "uevent": "DEVNAME=snd/" + name})
	linkSysfs(t, filepath.Join(dir, "subsystem"), filepath.Join(draSysfsRoot, "class", "sound"))
}

func plugInUSBCard(t *testing.T, c usbCard) {
	t.Helper()
	usb := filepath.Join(draSysfsRoot, "bus", "usb")
	device, iface := filepath.Join(usb, "devices", c.port), filepath.Join(usb, "devices", c.port+":"+c.iface)
	writeSysfs(t, device, map[string]string{"idVendor": c.vendor, "idProduct": c.product, "busnum": "1", "devnum": fmt.Sprint(c.devnum)})
	linkSysfs(t, filepath.Join(device, "driver"), filepath.Join(usb, "drivers", "usb"))
	writeSysfs(t, iface, map[string]string{"modalias": "usb:v" + c.vendor + "p" + c.product + "ic01", "bInterfaceClass": "01"})
	linkSysfs(t, filepath.Join(iface, "driver"), filepath.Join(usb, "drivers", "snd-usb-audio"))
	for i, name := range c.nodes {
		soundNode(t, filepath.Join(iface, "sound", fmt.Sprintf("card%d", c.index), name), name, c.index*32+i)
	}
}

// loadRouter writes what snd_seq registers when it loads.
func loadRouter(t *testing.T) {
	t.Helper()
	soundNode(t, filepath.Join(draSysfsRoot, "class", "sound", "seq"), "seq", 1)
	writeSysfs(t, filepath.Join(draSysfsRoot, "module", "snd_seq"), nil)
}

// loadVirtualCables writes the platform device and the card that
// snd_virmidi registers when it loads.
func loadVirtualCables(t *testing.T, index int) {
	t.Helper()
	platform := filepath.Join(draSysfsRoot, "bus", "platform")
	device := filepath.Join(draSysfsRoot, "devices", "platform", "snd_virmidi.0")
	writeSysfs(t, device, map[string]string{"modalias": "platform:snd_virmidi"})
	linkSysfs(t, filepath.Join(device, "driver"), filepath.Join(platform, "drivers", "snd_virmidi"))
	linkSysfs(t, filepath.Join(device, "subsystem"), platform)
	linkSysfs(t, filepath.Join(platform, "devices", "snd_virmidi.0"), device)
	names := []string{fmt.Sprintf("controlC%d", index)}
	for port := range 4 {
		names = append(names, fmt.Sprintf("midiC%dD%d", index, port))
	}
	for i, name := range names {
		dir := filepath.Join(device, "sound", fmt.Sprintf("card%d", index), name)
		soundNode(t, dir, name, index*32+i)
		linkSysfs(t, filepath.Join(draSysfsRoot, "dev", "char", fmt.Sprintf("116:%d", index*32+i)), dir)
	}
}

// offeredDevices returns the devices that a pass publishes now.
func offeredDevices(t *testing.T) []kubernetes.SliceDevice {
	t.Helper()
	inventory := readDeviceInventory(draSysfsRoot)
	if err := inventory.err(); err != nil {
		t.Fatal(err)
	}
	return inventory.offered(memoryBacked(), nil)
}

// roles returns the attributes from the sound and midi domains that are
// true on each device.
func roles(devices []kubernetes.SliceDevice) map[string]string {
	out := map[string]string{}
	for _, d := range devices {
		var found []string
		for name, value := range d.Attributes {
			if domain, attribute, ok := strings.Cut(name, "/"); ok && (domain == "sound.liken.sh" || domain == "midi.liken.sh") && value.Bool != nil && *value.Bool {
				found = append(found, attribute)
			}
		}
		slices.Sort(found)
		out[d.Name] = strings.Join(found, " ")
	}
	return out
}

// emptyMachine points the inventory at a sysfs with no devices.
func emptyMachine(t *testing.T) {
	t.Helper()
	saved := draSysfsRoot
	draSysfsRoot = t.TempDir()
	t.Cleanup(func() { draSysfsRoot = saved })
	writeSysfs(t, filepath.Join(draSysfsRoot, "bus"), nil)
}

func TestTheMIDIOfACardIsADeviceOfItsOwn(t *testing.T) {
	cases := []struct {
		name string
		load func(t *testing.T)
		want map[string]string
	}{
		{"a mixer with audio and MIDI", func(t *testing.T) { plugInUSBCard(t, mixer) },
			map[string]string{"usb-1-4-1-0": "supportsSound", "usb-1-4-1-0-midi": "supportsMidi"}},
		{"a keyboard", func(t *testing.T) { plugInUSBCard(t, keyboard) }, map[string]string{"usb-1-6-1-1": "supportsMidi"}},
		{"virtual cables on card 0", func(t *testing.T) { loadVirtualCables(t, 0) }, map[string]string{"platform-snd-virmidi-0": "supportsMidi"}},
		{"virtual cables on card 3", func(t *testing.T) { loadVirtualCables(t, 3) }, map[string]string{"platform-snd-virmidi-0": "supportsMidi"}},
		{"the router", loadRouter, map[string]string{"sound-seq": "router"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			emptyMachine(t)
			c.load(t)
			if got := roles(offeredDevices(t)); !maps.Equal(got, c.want) {
				t.Errorf("devices = %v, want %v", got, c.want)
			}
		})
	}
}

func TestEachHalfOfACardHasItsOwnNodes(t *testing.T) {
	const bus = "/dev/bus/usb/001/007"
	cases := []struct {
		name  string
		nodes []hardware.DeliveredNode
		want  map[string][]string
	}{
		{"a mixer",
			[]hardware.DeliveredNode{node("sound", "/dev/snd/controlC1"), node("sound", "/dev/snd/midiC1D0"), node("sound", "/dev/snd/pcmC1D0c"), node("sound", "/dev/snd/pcmC1D0p")},
			map[string][]string{
				"":      {"/dev/snd/controlC1", "/dev/snd/pcmC1D0c", "/dev/snd/pcmC1D0p", bus},
				"-midi": {"/dev/snd/controlC1", "/dev/snd/midiC1D0"}}},
		{"a keyboard with MIDI 1.0 and MIDI 2.0 nodes",
			[]hardware.DeliveredNode{node("sound", "/dev/snd/controlC2"), node("sound", "/dev/snd/midiC2D1"), node("sound", "/dev/snd/umpC2D0")},
			map[string][]string{"": {"/dev/snd/controlC2", "/dev/snd/midiC2D1", "/dev/snd/umpC2D0", bus}}},
		{"a card with hwdep, jack, and MIDI 2.0 nodes",
			[]hardware.DeliveredNode{node("input", "/dev/input/event9"), node("sound", "/dev/snd/controlC1"), node("sound", "/dev/snd/hwC1D0"), node("sound", "/dev/snd/pcmC1D0p"), node("sound", "/dev/snd/umpC1D0")},
			map[string][]string{
				"":      {"/dev/input/event9", "/dev/snd/controlC1", "/dev/snd/hwC1D0", "/dev/snd/pcmC1D0p", bus},
				"-midi": {"/dev/snd/controlC1", "/dev/snd/umpC1D0"}}},
		{"a card with the OSS nodes of its MIDI ports and its mixer",
			[]hardware.DeliveredNode{node("sound", "/dev/admmidi1"), node("sound", "/dev/amidi1"), node("sound", "/dev/snd/controlC1"), node("sound", "/dev/dmmidi1"), node("sound", "/dev/midi1"), node("sound", "/dev/snd/midiC1D0"), node("sound", "/dev/mixer1"), node("sound", "/dev/snd/pcmC1D0p")},
			map[string][]string{
				"":      {"/dev/snd/controlC1", "/dev/mixer1", "/dev/snd/pcmC1D0p", bus},
				"-midi": {"/dev/admmidi1", "/dev/amidi1", "/dev/snd/controlC1", "/dev/dmmidi1", "/dev/midi1", "/dev/snd/midiC1D0"}}},
		{"a card with only MIDI and other nodes",
			[]hardware.DeliveredNode{node("input", "/dev/input/event9"), node("sound", "/dev/snd/controlC1"), node("sound", "/dev/snd/hwC1D0"), node("sound", "/dev/snd/midiC1D0")},
			map[string][]string{"": {"/dev/input/event9", "/dev/snd/controlC1", "/dev/snd/hwC1D0", "/dev/snd/midiC1D0", bus}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := map[string][]string{}
			for _, p := range publishDevices(hardware.Device{}, hardware.Delivery{Nodes: c.nodes, BusNode: bus}) {
				got[p.Suffix] = p.Nodes
				if p.Shareable || p.Subsystem != "sound" {
					t.Errorf("device %q is shareable: %v, with the subsystem %q; want an exclusive sound device", p.Suffix, p.Shareable, p.Subsystem)
				}
			}
			if !maps.EqualFunc(got, c.want, slices.Equal) {
				t.Errorf("nodes = %v, want %v", got, c.want)
			}
		})
	}
}

// A sound server plays and records through PCM nodes, so a card without
// one does not support it.
func TestOnlyACardWithPCMSupportsSound(t *testing.T) {
	cases := []struct {
		name  string
		nodes []string
		want  string
	}{
		{"playback", []string{"controlC1", "pcmC1D0p"}, "supportsSound"},
		{"capture", []string{"controlC1", "pcmC1D0c"}, "supportsSound"},
		{"controls alone", []string{"controlC1"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			emptyMachine(t)
			card := mixer
			card.nodes = c.nodes
			plugInUSBCard(t, card)
			if got, want := roles(offeredDevices(t)), map[string]string{"usb-1-4-1-0": c.want}; !maps.Equal(got, want) {
				t.Errorf("devices = %v, want %v", got, want)
			}
		})
	}
}

// A claim keeps the device name that it was allocated, across the
// upgrade and its reboot. So a claim from before the split, which has a
// card's bare name, must still give its pod a device that opens.
func TestAClaimResolvesAfterTheSplit(t *testing.T) {
	cases := []struct {
		name, allocated string
		want            []string
	}{
		{"the mixer, claimed before the split", "usb-1-4-1-0",
			[]string{"/dev/snd/controlC1", "/dev/snd/pcmC1D0c", "/dev/snd/pcmC1D0p", "/dev/bus/usb/001/007"}},
		{"the keyboard, claimed as a sound card", "usb-1-6-1-1",
			[]string{"/dev/snd/controlC2", "/dev/snd/midiC2D0", "/dev/bus/usb/001/008"}},
		{"the mixer's MIDI", "usb-1-4-1-0-midi", []string{"/dev/snd/controlC1", "/dev/snd/midiC1D0"}},
		{"the router", "sound-seq", []string{"/dev/snd/seq"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fixture := newDRAFixture(t)
			plugInUSBCard(t, mixer)
			plugInUSBCard(t, keyboard)
			loadRouter(t)
			fixture.allocated = c.allocated

			prepared(t, fixture)

			if got := specPaths(t, fixture, "claim-1"); !slices.Equal(got, c.want) {
				t.Errorf("the container gets %q, want %q", got, c.want)
			}
		})
	}
}

// When the operator restarts with no reboot, the CDI spec of the older
// release still lists the whole card, and the refresh takes the MIDI
// node out of it for the next container.
func TestARefreshRemovesTheMIDIFromAnAudioClaim(t *testing.T) {
	fixture := newDRAFixture(t)
	plugInUSBCard(t, mixer)
	whole := []string{"/dev/snd/controlC1", "/dev/snd/midiC1D0", "/dev/snd/pcmC1D0c", "/dev/snd/pcmC1D0p", "/dev/bus/usb/001/007"}
	if err := writeCDISpec("claim-1", []cdiDevice{{Name: "claim-1-usb-1-4-1-0", ContainerEdits: cdiEdits{DeviceNodes: deviceNodes(whole)}}}); err != nil {
		t.Fatal(err)
	}

	refreshDeviceInventory(draSysfsRoot, nil, machineEvents{})

	want := []string{"/dev/snd/controlC1", "/dev/snd/pcmC1D0c", "/dev/snd/pcmC1D0p", "/dev/bus/usb/001/007"}
	if got := specPaths(t, fixture, "claim-1"); !slices.Equal(got, want) {
		t.Errorf("the next container gets %q, want %q", got, want)
	}
}

func TestAKeyboardLeavesAnAudioClaimAlone(t *testing.T) {
	fixture := newDRAFixture(t)
	fixture.owner = podOwner
	fixture.allocated = "usb-1-4-1-0"
	plugInUSBCard(t, mixer)
	prepared(t, fixture)
	audio := func() string {
		t.Helper()
		refreshDeviceInventory(draSysfsRoot, nil, machineEvents{})
		devices := taintUnplugged(offeredDevices(t), unpluggedDevices())
		i := slices.IndexFunc(devices, func(d kubernetes.SliceDevice) bool { return d.Name == "usb-1-4-1-0" })
		if i < 0 {
			t.Fatalf("no device usb-1-4-1-0 in %v", roles(devices))
		}
		published, err := json.Marshal(devices[i])
		if err != nil {
			t.Fatal(err)
		}
		spec, err := os.ReadFile(cdiSpecPath("claim-1"))
		if err != nil {
			t.Fatal(err)
		}
		return string(published) + "\n" + string(spec)
	}
	before := audio()

	plugInUSBCard(t, keyboard)
	loadRouter(t)
	during := audio()
	for _, name := range []string{"1-6:1.1", "1-6"} {
		if err := os.RemoveAll(filepath.Join(draSysfsRoot, "bus", "usb", "devices", name)); err != nil {
			t.Fatal(err)
		}
	}
	after := audio()

	if during != before || after != before {
		t.Errorf("the audio device and its CDI spec were\n%s\nand became\n%s\nwith a keyboard and\n%s\nafter it left; want no change", before, during, after)
	}
}

func TestTheRouterIsExclusiveAndNamesItsModule(t *testing.T) {
	emptyMachine(t)
	loadRouter(t)

	devices := offeredDevices(t)

	want := map[string]kubernetes.DeviceAttribute{
		"class": kubernetes.AttrString("sequencer"), "subsystem": kubernetes.AttrString("sound"),
		"driver": kubernetes.AttrString("snd_seq"), "midi.liken.sh/router": kubernetes.AttrBool(true),
	}
	if len(devices) != 1 || devices[0].AllowMultipleAllocations != nil || !sameSliceDevices(devices, []kubernetes.SliceDevice{{Name: "sound-seq", Attributes: want}}) {
		t.Errorf("devices = %+v, want sound-seq alone, exclusive, with the attributes %v", devices, want)
	}
}

// /dev/snd/timer is beside the router in sysfs, and no device has it.
func TestPrepareRefusesTheRouterWhenItsModuleIsNotLoaded(t *testing.T) {
	fixture := newDRAFixture(t)
	fixture.allocated = "sound-seq"
	soundNode(t, filepath.Join(draSysfsRoot, "class", "sound", "timer"), "timer", 33)

	resp, err := fixture.plugin.NodePrepareResources(t.Context(), &drav1.NodePrepareResourcesRequest{
		Claims: []*drav1.Claim{{Namespace: "media", Name: "stick", Uid: "claim-1"}},
	})

	if err != nil || resp.Claims["claim-1"].Error == "" {
		t.Errorf("response = %+v, %v; want a refusal of the claim", resp, err)
	}
}

func TestARouterThatCannotBeReadMakesTheInventoryIncomplete(t *testing.T) {
	emptyMachine(t)
	loadRouter(t)
	if err := os.Remove(filepath.Join(draSysfsRoot, "class", "sound", "seq", "uevent")); err != nil {
		t.Fatal(err)
	}

	if inventory := readDeviceInventory(draSysfsRoot); inventory.err() == nil {
		t.Error("the inventory is complete, want an error for the router")
	}
}
