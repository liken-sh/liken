package main

// The hardware labels repeat the conditions of the operators' claims, so
// this test evaluates the claims that the operators ship and compares.
// It uses the scheduler's own CEL library. The reads list of the go job
// in package.toml has each file, so CI runs this test when an operator
// changes one.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	resourceapi "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/dynamic-resource-allocation/cel"

	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/kubernetes"
)

// labelClaims has, for each hardware label, the manifests of the
// DaemonSet whose claim the label repeats, with its DeviceClasses.
var labelClaims = []struct {
	label     string
	manifests []string
}{
	{"liken.sh/sound", []string{"audio-operator/deploy/operator.yaml", "audio-operator/deploy/deviceclasses.yaml"}},
	{"liken.sh/bluetooth", []string{"bluetooth-operator/deploy/operator.yaml", "bluetooth-operator/deploy/deviceclasses.yaml"}},
	{"liken.sh/cec", []string{"equipment-operator/deploy/cec.yaml", "equipment-operator/deploy/deviceclasses.yaml"}},
	{"liken.sh/gpu", []string{"media-operator/deploy/capabilities.yaml"}},
	{"liken.sh/display", []string{"display-operator/deploy/operator.yaml", "display-operator/deploy/deviceclasses.yaml"}},
}

// sampleDevice is one device with the driver that publishes it.
type sampleDevice struct {
	driver string
	kubernetes.SliceDevice
}

// sampleMachine is a machine with the devices that liken publishes for
// its hardware, and the slices of the other drivers on it.
type sampleMachine struct {
	name    string
	own     []kubernetes.SliceDevice
	others  []kubernetes.ResourceSlice
	present []string
}

func published(d hardware.Device, nodes ...hardware.DeliveredNode) []kubernetes.SliceDevice {
	delivery := hardware.Delivery{Nodes: nodes}
	if d.Bus == "usb" {
		delivery.BusNode = "/dev/bus/usb/001/008"
	}
	return inventoryDevices([]hardware.Device{d}, delivering(delivery), noRoles, nil)
}

func node(subsystem, path string) hardware.DeliveredNode {
	return hardware.DeliveredNode{Path: path, Subsystem: subsystem}
}

func gpuAt(address string, nodes ...hardware.DeliveredNode) []kubernetes.SliceDevice {
	return published(hardware.Device{Bus: "pci", Address: address, Driver: "i915", Class: "display"}, nodes...)
}

func otherSlice(name, driver string, devices ...kubernetes.SliceDevice) kubernetes.ResourceSlice {
	return kubernetes.ResourceSlice{
		APIVersion: "resource.k8s.io/v1", Kind: "ResourceSlice",
		Metadata: kubernetes.ResourceSliceMeta{Name: name},
		Spec: kubernetes.ResourceSliceSpec{Driver: driver, NodeName: "node-1",
			Pool: kubernetes.ResourcePool{Name: "node-1", Generation: 1, ResourceSliceCount: 1}, Devices: devices},
	}
}

// mediaBus is the slice that bluetooth-operator publishes for an adapter.
func mediaBus(taints ...kubernetes.DeviceTaint) kubernetes.ResourceSlice {
	return otherSlice("node-1-bluetooth.liken.sh", "bluetooth.liken.sh", kubernetes.SliceDevice{
		Name:       "media-bus",
		Attributes: map[string]kubernetes.DeviceAttribute{supportsSoundAttribute: kubernetes.AttrBool(true), "kind": kubernetes.AttrString("mediaBus")},
		Taints:     taints,
	})
}

func sampleMachines() []sampleMachine {
	card, render, wire := node("drm", "/dev/dri/card0"), node("drm", "/dev/dri/renderD128"), node("i2c-dev", "/dev/i2c-0")
	soundCard := published(hardware.Device{Bus: "pci", Address: "0000:00:1f.3", Driver: "snd_hda_intel", Class: "multimedia"}, node("sound", "/dev/snd/controlC0"), node("sound", "/dev/snd/pcmC0D0p"))
	midiKeyboard := published(hardware.Device{Bus: "usb", Address: "1-6:1.1", Driver: "snd-usb-audio", Class: "audio"}, node("sound", "/dev/snd/controlC2"), node("sound", "/dev/snd/midiC2D0"))
	midiMixer := published(hardware.Device{Bus: "usb", Address: "1-4:1.0", Driver: "snd-usb-audio", Class: "audio"},
		node("sound", "/dev/snd/controlC1"), node("sound", "/dev/snd/midiC1D0"), node("sound", "/dev/snd/pcmC1D0p"))
	router := kubernetes.SliceDevice{Name: "sound-seq", Attributes: map[string]kubernetes.DeviceAttribute{
		"subsystem": kubernetes.AttrString("sound"), "midi.liken.sh/router": kubernetes.AttrBool(true)}}
	adapter := published(hardware.Device{Bus: "usb", Address: "1-8:1.0", Driver: "btusb", Class: "wireless"})
	usbCEC := published(hardware.Device{Bus: "usb", Address: "1-2:1.0", Driver: "extron-da-hd-4k-plus-cec", Class: "comm"}, node("cec", "/dev/cec0"))
	boardWire := published(hardware.Device{Bus: "pci", Address: "0000:00:1f.4", Driver: "i801_smbus", Class: "bus"}, node("i2c-dev", "/dev/i2c-9"))
	stick := published(hardware.Device{Bus: "usb", Address: "2-1:1.0", Driver: "uas", Class: "mass-storage"}, node("block", "/dev/sda"))
	silent := otherSlice("node-1-sound.example.com", "sound.example.com", kubernetes.SliceDevice{Name: "silent",
		Attributes: map[string]kubernetes.DeviceAttribute{supportsSoundAttribute: kubernetes.AttrBool(false)}})
	imitator := otherSlice("node-1-gpu.example.com", "gpu.example.com", kubernetes.SliceDevice{Name: "gpu",
		Attributes: map[string]kubernetes.DeviceAttribute{
			"renderNode": kubernetes.AttrBool(true), "displayNode": kubernetes.AttrBool(true),
			"driver": kubernetes.AttrString("btusb"), "subsystem": kubernetes.AttrString("cec")}})
	return []sampleMachine{
		{name: "no devices"},
		{name: "a USB stick", own: stick},
		{name: "a sound card", own: soundCard, present: []string{"liken.sh/sound"}},
		{name: "a MIDI keyboard", own: midiKeyboard},
		{name: "a mixer with audio and MIDI", own: midiMixer, present: []string{"liken.sh/sound"}},
		{name: "the MIDI router", own: []kubernetes.SliceDevice{router}, present: []string{"liken.sh/midi"}},
		{name: "the MIDI router and a keyboard", own: append(midiKeyboard, router), present: []string{"liken.sh/midi"}},
		{name: "a Bluetooth adapter with no media bus", own: adapter, present: []string{"liken.sh/bluetooth"}},
		{name: "a Bluetooth adapter with a media bus and no sound card", own: adapter,
			others: []kubernetes.ResourceSlice{mediaBus()}, present: []string{"liken.sh/bluetooth", "liken.sh/sound"}},
		{name: "a media bus whose adapter is unplugged",
			others: []kubernetes.ResourceSlice{mediaBus(kubernetes.DeviceTaint{Key: "bluetooth.liken.sh/disconnected", Effect: "NoSchedule"})}},
		{name: "a sound card, and a media bus whose adapter is unplugged", own: soundCard, present: []string{"liken.sh/sound"},
			others: []kubernetes.ResourceSlice{mediaBus(kubernetes.DeviceTaint{Key: "bluetooth.liken.sh/disconnected", Effect: "NoSchedule"})}},
		{name: "another driver's device without sound", others: []kubernetes.ResourceSlice{silent}},
		{name: "another driver's device with the attributes of a GPU", others: []kubernetes.ResourceSlice{imitator}},
		{name: "a USB CEC adapter", own: usbCEC, present: []string{"liken.sh/cec"}},
		{name: "a GPU with CEC on DisplayPort", own: gpuAt("0000:00:02.0", card, render, node("cec", "/dev/cec0")),
			present: []string{"liken.sh/cec", "liken.sh/gpu"}},
		{name: "a GPU that only renders", own: gpuAt("0000:00:02.0", render), present: []string{"liken.sh/gpu"}},
		{name: "a GPU with no i2c bus", own: gpuAt("0000:00:02.0", card, render), present: []string{"liken.sh/gpu"}},
		{name: "a GPU with an i2c bus", own: gpuAt("0000:00:02.0", card, render, wire), present: []string{"liken.sh/display", "liken.sh/gpu"}},
		{name: "a GPU with no i2c bus, and an i2c bus of the board",
			own: slices.Concat(gpuAt("0000:00:02.0", card, render), boardWire), present: []string{"liken.sh/gpu"}},
		{name: "two GPUs, one with the display output and one with the i2c bus",
			own: slices.Concat(gpuAt("0000:00:02.0", card, render), gpuAt("0000:01:00.0", node("drm", "/dev/dri/renderD129"), wire)), present: []string{"liken.sh/gpu"}},
		{name: "two GPUs, and one has a display output and an i2c bus",
			own:     slices.Concat(gpuAt("0000:00:02.0", node("drm", "/dev/dri/renderD129")), gpuAt("0000:01:00.0", card, render, wire)),
			present: []string{"liken.sh/display", "liken.sh/gpu"}},
	}
}

func (m sampleMachine) devices() []sampleDevice {
	var out []sampleDevice
	for _, d := range m.own {
		out = append(out, sampleDevice{kubernetes.DriverName, d})
	}
	for _, s := range m.others {
		for _, d := range s.Spec.Devices {
			out = append(out, sampleDevice{s.Spec.Driver, d})
		}
	}
	return out
}

// labels returns the keys that the operator's own conditions make
// present.
func (m sampleMachine) labels() []string {
	var keys []string
	observed := hardwareObservation{own: m.own, others: m.others, complete: true, othersRead: true}
	for _, l := range hardwareLabels {
		if present, _ := observed.has(l); present {
			keys = append(keys, l.key)
		}
	}
	return keys
}

func TestTheHardwareLabelsOfAMachine(t *testing.T) {
	for _, m := range sampleMachines() {
		t.Run(m.name, func(t *testing.T) {
			if got := m.labels(); !slices.Equal(got, m.present) {
				t.Errorf("present = %q, want %q", got, m.present)
			}
		})
	}
}

func TestTheHardwareLabelsAgreeWithTheClaims(t *testing.T) {
	for _, c := range labelClaims {
		claim := readShippedClaim(t, c.manifests)
		for _, m := range sampleMachines() {
			t.Run(claim.template+" on "+m.name, func(t *testing.T) {
				matches := claim.allocates(t, m.devices(), nil)
				if labeled := slices.Contains(m.labels(), c.label); labeled != matches {
					t.Errorf("%s is present: %v, and the claim can match: %v; want them equal", c.label, labeled, matches)
				}
			})
		}
	}
}

// display-capture follows liken.sh/display, because it does nothing
// without display-operator. Its claim requests only a render node, so
// each machine with a display must satisfy it.
func TestAMachineWithADisplaySatisfiesTheClaimOfDisplayCapture(t *testing.T) {
	claim := readShippedClaim(t, []string{"display-operator/deploy/capture.yaml", "display-operator/deploy/deviceclasses.yaml"})
	displays := slices.DeleteFunc(sampleMachines(), func(m sampleMachine) bool { return !slices.Contains(m.labels(), "liken.sh/display") })
	if len(displays) == 0 {
		t.Fatal("no sample machine has liken.sh/display present")
	}
	for _, m := range displays {
		t.Run(m.name, func(t *testing.T) {
			if !claim.allocates(t, m.devices(), nil) {
				t.Error("liken.sh/display is present, and the claim of display-capture cannot match")
			}
		})
	}
}

// unclaimedLabels names the component whose claim each label will
// follow, for a label whose component does not exist yet. Nothing
// compares such a label with a claim.
var unclaimedLabels = map[string]string{"liken.sh/midi": "midi-operator"}

// Every label must have a claim here or be in unclaimedLabels, so a new
// label cannot skip the comparison.
func TestEveryHardwareLabelHasAClaimToAgreeWith(t *testing.T) {
	compared, defined := map[string]bool{}, map[string]bool{}
	for _, c := range labelClaims {
		compared[c.label] = true
	}
	for label := range unclaimedLabels {
		compared[label] = true
	}
	for _, l := range hardwareLabels {
		defined[l.key] = true
	}
	if !reflect.DeepEqual(compared, defined) {
		t.Errorf("labels compared with a claim or in unclaimedLabels: %v, want %v", compared, defined)
	}
}

// When the component exists, its claim belongs in labelClaims.
func TestTheComponentOfAnUnclaimedLabelDoesNotExist(t *testing.T) {
	for label, component := range unclaimedLabels {
		t.Run(label, func(t *testing.T) {
			if _, err := os.Stat(filepath.Join("..", "..", component)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("looking for %s/: %v; move %s to labelClaims, and add the manifests to the go job's reads in package.toml", component, err, label)
			}
		})
	}
}

// shippedClaim is the claim template of a DaemonSet, with the selectors
// of its classes.
type shippedClaim struct {
	template    string
	requests    []resourceapi.DeviceRequest
	constraints []resourceapi.DeviceConstraint
	selectors   map[string][]cel.CompilationResult
}

func readShippedClaim(t *testing.T, manifests []string) shippedClaim {
	t.Helper()
	claim := shippedClaim{selectors: map[string][]cel.CompilationResult{}}
	var claimed []string
	templates := map[string]resourceapi.DeviceClaim{}
	compiler := cel.GetCompiler(cel.Features{EnableConsumableCapacity: true})
	for _, manifest := range manifests {
		for _, document := range yamlDocuments(t, filepath.Join("..", "..", manifest)) {
			var kind metav1.TypeMeta
			decode(t, document, &kind)
			switch kind.Kind {
			case "DeviceClass":
				var class resourceapi.DeviceClass
				decode(t, document, &class)
				for _, s := range class.Spec.Selectors {
					compiled := compiler.CompileCELExpression(s.CEL.Expression, cel.Options{})
					if compiled.Error != nil {
						t.Fatalf("compiling the DeviceClass %s: %v", class.Name, compiled.Error)
					}
					claim.selectors[class.Name] = append(claim.selectors[class.Name], compiled)
				}
			case "ResourceClaimTemplate":
				var found resourceapi.ResourceClaimTemplate
				decode(t, document, &found)
				templates[found.Name] = found.Spec.Spec.Devices
			case "DaemonSet":
				var set appsv1.DaemonSet
				decode(t, document, &set)
				for _, c := range set.Spec.Template.Spec.ResourceClaims {
					if c.ResourceClaimTemplateName == nil {
						t.Fatalf("the claim %s of the DaemonSet %s names no template", c.Name, set.Name)
					}
					claimed = append(claimed, *c.ResourceClaimTemplateName)
				}
			}
		}
	}
	if len(claimed) != 1 {
		t.Fatalf("the DaemonSets of %q claim %q, want one claim", manifests, claimed)
	}
	claim.template = claimed[0]
	devices := templates[claim.template]
	claim.requests, claim.constraints = devices.Requests, devices.Constraints
	if len(claim.requests) == 0 {
		t.Fatalf("%q has no ResourceClaimTemplate %s with requests", manifests, claim.template)
	}
	for _, request := range claim.requests {
		if request.Exactly == nil || request.Exactly.Count > 1 {
			t.Fatalf("the request %s of %s has firstAvailable or a count above 1, and this test and the labels read only requests for one device or for all", request.Name, claim.template)
		}
	}
	return claim
}

func yamlDocuments(t *testing.T, path string) [][]byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reader := yaml.NewDocumentDecoder(io.NopCloser(bytes.NewReader(raw)))
	defer reader.Close()
	var out [][]byte
	buffer := make([]byte, len(raw)+1)
	for {
		n, err := reader.Read(buffer)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		out = append(out, slices.Clone(buffer[:n]))
	}
}

func decode(t *testing.T, document []byte, into any) {
	t.Helper()
	if err := yaml.Unmarshal(document, into); err != nil {
		t.Fatal(err)
	}
}

// allocates reports whether each remaining request can have a device of
// its own, under the claim's constraints.
//
// A request with the mode All needs one device at least, so it counts as
// a request for one. The scheduler is stricter: it refuses a claim for
// All while any matching device has a taint that the request does not
// tolerate. The label stays present then on purpose, because absent
// would delete the audio pod that is running, each time a Bluetooth
// adapter is unplugged.
func (c shippedClaim) allocates(t *testing.T, devices []sampleDevice, chosen []sampleDevice) bool {
	t.Helper()
	if len(chosen) == len(c.requests) {
		return c.constrained(t, chosen)
	}
	request := c.requests[len(chosen)].Exactly
	return slices.ContainsFunc(devices, func(d sampleDevice) bool {
		taken := slices.ContainsFunc(chosen, func(other sampleDevice) bool { return other.driver == d.driver && other.Name == d.Name })
		return !taken && c.selects(t, request, d) && c.allocates(t, devices, append(slices.Clone(chosen), d))
	})
}

// selects evaluates a request's class and taints for one device, as the
// scheduler does.
func (c shippedClaim) selects(t *testing.T, request *resourceapi.ExactDeviceRequest, d sampleDevice) bool {
	t.Helper()
	selectors, ok := c.selectors[request.DeviceClassName]
	if !ok {
		t.Fatalf("no manifest has the DeviceClass %s", request.DeviceClassName)
	}
	if len(request.Selectors) > 0 {
		t.Fatalf("the request for %s has selectors of its own, and this test reads only the class", request.DeviceClassName)
	}
	attributes := typedAttributes(t, d)
	for _, selector := range selectors {
		matches, _, err := selector.DeviceMatches(t.Context(), cel.Device{Driver: d.driver, Attributes: attributes})
		if err != nil {
			t.Fatalf("evaluating the DeviceClass %s for %s: %v", request.DeviceClassName, d.Name, err)
		}
		if !matches {
			return false
		}
	}
	return !slices.ContainsFunc(d.Taints, func(taint kubernetes.DeviceTaint) bool {
		return !slices.ContainsFunc(request.Tolerations, func(by resourceapi.DeviceToleration) bool {
			return by.Key == taint.Key && string(by.Effect) == taint.Effect
		})
	})
}

func typedAttributes(t *testing.T, d sampleDevice) map[resourceapi.QualifiedName]resourceapi.DeviceAttribute {
	t.Helper()
	raw, err := json.Marshal(d.Attributes)
	if err != nil {
		t.Fatal(err)
	}
	var typed map[resourceapi.QualifiedName]resourceapi.DeviceAttribute
	decode(t, raw, &typed)
	return typed
}

// constrained reports whether the devices of each constraint's requests
// have the same value of its attribute.
func (c shippedClaim) constrained(t *testing.T, chosen []sampleDevice) bool {
	t.Helper()
	for _, constraint := range c.constraints {
		var first *resourceapi.DeviceAttribute
		for i, request := range c.requests {
			if len(constraint.Requests) > 0 && !slices.Contains(constraint.Requests, request.Name) {
				continue
			}
			value, ok := qualifiedAttribute(t, chosen[i], *constraint.MatchAttribute)
			if !ok || first != nil && !reflect.DeepEqual(*first, value) {
				return false
			}
			first = &value
		}
	}
	return true
}

// qualifiedAttribute reads an attribute by its full name. A name with no
// domain on the device is in the domain of its driver.
func qualifiedAttribute(t *testing.T, d sampleDevice, name resourceapi.FullyQualifiedName) (resourceapi.DeviceAttribute, bool) {
	t.Helper()
	for key, value := range typedAttributes(t, d) {
		if string(key) == string(name) || d.driver+"/"+string(key) == string(name) {
			return value, true
		}
	}
	return resourceapi.DeviceAttribute{}, false
}
