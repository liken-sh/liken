package main

// The labels on the Node that say which hardware the machine has.
//
// A device operator runs as a DaemonSet whose pod claims the hardware.
// The DaemonSet controller reads a node's labels and never its devices,
// so without a label it makes a pod for a machine that has no such
// hardware, and the pod stays Pending. Each DaemonSet therefore skips a
// Node that has the label of its hardware with the value absent. Root
// plan 106 has the design.
//
// A label is present when the claims of its pods can match, so each
// condition below repeats the claim's DeviceClass selectors. The test
// TestTheHardwareLabelsAgreeWithTheClaims evaluates the selectors that
// the operators ship, and fails when a condition differs from them. No
// operator claims the MIDI router yet, so nothing checks liken.sh/midi.
//
// The conditions read the devices of this pass's sysfs walk, and not
// the ResourceSlice. When a held device is unplugged, the slice still
// lists its name (unplugged.go), and the walk does not. The devices of
// other DRA drivers come from their ResourceSlices for this node.
//
// A device that resets or moves to another port disappears for a few
// seconds. So a label changes to present in the pass that finds the
// device, and to absent only after absentDelay with no device.

import (
	"cmp"
	"slices"
	"time"

	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

const (
	hardwarePresent = "present"
	hardwareAbsent  = "absent"

	// absentDelay is how long a device must be missing before its
	// label changes to absent.
	absentDelay = 30 * time.Second
)

// hardwareLabel is one label and the condition for present.
type hardwareLabel struct {
	key string

	// device describes what the label reports, for its Event.
	device string

	// anyDriver is true when the claim's DeviceClass accepts the devices
	// of every DRA driver, and false when it accepts only liken.sh.
	anyDriver bool

	// matches reports whether a claim for this hardware can match these
	// devices. The devices are all from one driver.
	matches func(devices []kubernetes.SliceDevice) bool
}

var hardwareLabels = []hardwareLabel{
	{key: "liken.sh/bluetooth", device: "Bluetooth adapter", matches: anyDevice(isBluetoothAdapter)},
	{key: "liken.sh/cec", device: "CEC adapter", matches: anyDevice(isCECAdapter)},
	{key: "liken.sh/display", device: "GPU with a display output and its i2c bus", matches: hasDisplay},
	{key: "liken.sh/gpu", device: "GPU with a render node", matches: anyDevice(isRenderDevice)},
	{key: "liken.sh/midi", device: "MIDI router", matches: anyDevice(isMIDIRouter)},
	{key: "liken.sh/sound", device: "sound device", anyDriver: true, matches: anyDevice(supportsSound)},
}

func anyDevice(is func(kubernetes.SliceDevice) bool) func([]kubernetes.SliceDevice) bool {
	return func(devices []kubernetes.SliceDevice) bool { return slices.ContainsFunc(devices, is) }
}

// stringAttribute returns one string attribute of a slice device, or
// "" when the device has no such attribute.
func stringAttribute(d kubernetes.SliceDevice, name string) string {
	if value := d.Attributes[name].String; value != nil {
		return *value
	}
	return ""
}

func boolAttribute(d kubernetes.SliceDevice, name string) bool {
	value := d.Attributes[name].Bool
	return value != nil && *value
}

func supportsSound(d kubernetes.SliceDevice) bool { return boolAttribute(d, supportsSoundAttribute) }

// isMIDIRouter matches the router and not a card with MIDI ports, so the
// pod that connects instruments is already running when a person plugs in
// the first one.
func isMIDIRouter(d kubernetes.SliceDevice) bool { return boolAttribute(d, midiRouterAttribute) }

func isBluetoothAdapter(d kubernetes.SliceDevice) bool {
	return stringAttribute(d, "driver") == "btusb"
}

func isCECAdapter(d kubernetes.SliceDevice) bool {
	return stringAttribute(d, "subsystem") == "cec"
}

func isRenderDevice(d kubernetes.SliceDevice) bool {
	_, ok := d.Attributes["renderNode"]
	return ok
}

// hasDisplay reports whether display-operator's claim can match. The
// claim requests a card node, a render node, and the i2c buses of the
// display outputs, and it requires the buses and the card node to have
// the same address.
func hasDisplay(devices []kubernetes.SliceDevice) bool {
	wires := map[string]bool{}
	for _, d := range devices {
		if stringAttribute(d, "subsystem") == "i2c-dev" && stringAttribute(d, "class") == "display" {
			wires[stringAttribute(d, "address")] = true
		}
	}
	return slices.ContainsFunc(devices, isRenderDevice) &&
		slices.ContainsFunc(devices, func(d kubernetes.SliceDevice) bool {
			_, card := d.Attributes["displayNode"]
			address := stringAttribute(d, "address")
			return card && address != "" && wires[address]
		})
}

// claimable returns the devices of another driver's slice that a new
// claim can get. A driver taints a device that it cannot reach, as
// bluetooth-operator does when its adapter is unplugged.
func claimable(slice kubernetes.ResourceSlice) []kubernetes.SliceDevice {
	return slices.DeleteFunc(slices.Clone(slice.Spec.Devices), func(d kubernetes.SliceDevice) bool {
		return slices.ContainsFunc(d.Taints, func(t kubernetes.DeviceTaint) bool {
			return t.Effect == "NoSchedule" || t.Effect == "NoExecute"
		})
	})
}

// labelsFrom returns the keys of the labels that another driver's slice
// makes present.
func labelsFrom(slice kubernetes.ResourceSlice) []string {
	devices := claimable(slice)
	var keys []string
	for _, l := range hardwareLabels {
		if l.anyDriver && l.matches(devices) {
			keys = append(keys, l.key)
		}
	}
	return keys
}

// hardwareObservation is what one pass knows about the machine's
// hardware.
type hardwareObservation struct {
	// own is the devices that this operator publishes, without the
	// unplugged ones. A failed walk gives none.
	own []kubernetes.SliceDevice

	// complete is true when own lists every device of the machine, so a
	// device that is not in it is missing.
	complete bool

	// others is the ResourceSlices of the other drivers on this node.
	others []kubernetes.ResourceSlice

	// othersRead is false when those slices could not be read.
	othersRead bool
}

// observeHardware reads what the labels depend on. offered is the
// devices that this pass's walk found to publish.
//
// Without the facts, the pass cannot know that a device is missing.
// init writes them after it loads the modules of spec.modules, so facts
// that can be read also mean that the drivers of this boot are loaded.
func observeHardware(r *reader, nodeName string, walk deviceInventory, offered []kubernetes.SliceDevice, facts *machine.MachineStatus) hardwareObservation {
	var o hardwareObservation
	if walk.err() == nil {
		o.own, o.complete = offered, facts != nil
	}
	others, err := r.otherSlices(nodeName)
	o.others, o.othersRead = others, err == nil
	return o
}

// has reports whether the machine has the label's hardware. known is
// false when the hardware was not found and a source that could list it
// was not read.
func (o hardwareObservation) has(l hardwareLabel) (present, known bool) {
	if l.matches(o.own) {
		return true, true
	}
	if !l.anyDriver {
		return false, o.complete
	}
	if slices.ContainsFunc(o.others, func(s kubernetes.ResourceSlice) bool { return slices.Contains(labelsFrom(s), l.key) }) {
		return true, true
	}
	return false, o.complete && o.othersRead
}

// hardwareMemory records when each label's hardware was first found
// missing. It is in memory only, because a restart of the operator only
// starts the delay again.
type hardwareMemory struct {
	missing map[string]time.Time
}

// hardwareDecision is the result of one pass. A label in neither map
// is unknown, and the pass leaves it as it is.
type hardwareDecision struct {
	// labels has the value of each label that the pass can decide.
	labels map[string]string

	// due has the time at which each label becomes absent, while its
	// hardware is missing for less than absentDelay.
	due map[string]time.Time
}

// decide compares the observation with the earlier passes. A pass that
// cannot tell whether the hardware is there starts the delay again,
// because the device can have returned unseen.
func (m *hardwareMemory) decide(o hardwareObservation, now time.Time) hardwareDecision {
	if m.missing == nil {
		m.missing = map[string]time.Time{}
	}
	d := hardwareDecision{labels: map[string]string{}, due: map[string]time.Time{}}
	for _, l := range hardwareLabels {
		present, known := o.has(l)
		if present || !known {
			delete(m.missing, l.key)
			if present {
				d.labels[l.key] = hardwarePresent
			}
			continue
		}
		since, already := m.missing[l.key]
		if !already {
			since = now
			m.missing[l.key] = since
		}
		if due := since.Add(absentDelay); now.Before(due) {
			d.due[l.key] = due
		} else {
			d.labels[l.key] = hardwareAbsent
		}
	}
	return d
}

// wakeWhenDue asks for a pass at the end of each delay. This is a
// deadline and not a poll: a device that returns first sends its own
// event. A label that is already absent needs no pass.
func (d hardwareDecision) wakeWhenDue(node *nodeObject, out *passOutcome) {
	for key, at := range d.due {
		if node.Metadata.Labels[key] != hardwareAbsent {
			out.wakeBy(at)
		}
	}
}

// labelChange is a hardware label that a pass sets to another value.
type labelChange struct {
	label    hardwareLabel
	from, to string
}

func (d hardwareDecision) changes(node *nodeObject) []labelChange {
	var out []labelChange
	for _, l := range hardwareLabels {
		if to, decided := d.labels[l.key]; decided && node.Metadata.Labels[l.key] != to {
			out = append(out, labelChange{label: l, from: node.Metadata.Labels[l.key], to: to})
		}
	}
	return out
}

// message is the message of the HardwareLabelChanged Event.
func (c labelChange) message() string {
	found := "has a "
	if c.to == hardwareAbsent {
		found = "has no "
	}
	return "Changed the Node label " + c.label.key + " from " + cmp.Or(c.from, "unset") + " to " + c.to +
		" because the machine " + found + c.label.device
}
