package main

// The ResourceSlice of a machine, where the scheduler finds the ports
// that a pod can claim. It has one device for each MidiPort, and the
// device has the port's name without the machine.

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/equality"

	"github.com/liken-sh/liken/kubernetes/resourceslice"
)

// disconnectedTaint keeps new pods off a port that is unplugged. It
// doesn't evict the pod that has the port, so a recorder survives a loose
// cable.
const disconnectedTaint = domain + "/disconnected"

// freeCablesAttribute is how many cables a claim for the device can get
// now. It's on each device and not once for the machine, so that a device
// whose claims may use only some of the cards can have a lower number.
//
// The scheduler doesn't count cables, and a pod whose claim gets none
// waits in ContainerCreating. So another operator reads the number before
// it creates a claim. It changes when a claim is prepared or ends, or when
// a card of cables comes or goes, and then the slice is written once.
const freeCablesAttribute = "freeCables"

func sliceName(machine string) string { return machine + "-" + domain }

// sliceDevices returns the ports that are plugged in, and the ones that
// aren't but that a claim still has.
func (n *node) sliceDevices(now *routed) []resourceapi.Device {
	free := int64(now.free)
	devices := map[string]resourceapi.Device{}
	add := func(port midiPort, taints ...resourceapi.DeviceTaint) {
		// Every instrument can serve several claims at once. The device has
		// no capacity, because a claim that asks for no amount of one takes
		// all of it.
		shared := true
		attributes := attributesOf(port)
		attributes[freeCablesAttribute] = resourceapi.DeviceAttribute{IntValue: &free}
		devices[port.Metadata.Name] = resourceapi.Device{
			Name:                     strings.TrimPrefix(port.Metadata.Name, slug(n.machine)+"-"),
			Attributes:               attributes,
			AllowMultipleAllocations: &shared,
			Taints:                   taints,
		}
	}
	for _, port := range now.held {
		add(port, resourceapi.DeviceTaint{Key: disconnectedTaint, Effect: resourceapi.DeviceTaintEffectNoSchedule})
	}
	for name, at := range now.found.jacks {
		add(midiPort{Metadata: metadata{Name: name}, Status: at.status})
	}
	var sorted []resourceapi.Device
	for _, name := range slices.Sorted(maps.Keys(devices)) {
		sorted = append(sorted, devices[name])
	}
	return sorted
}

// publishSlice makes the ResourceSlice match. The kubelet deletes the
// slice when it starts and when the driver has been away, and the watch
// starts the pass that writes it again.
func (n *node) publishSlice(devices []resourceapi.Device) error {
	owner, err := n.nodeOwner()
	if err != nil {
		return err
	}
	result, err := resourceslice.Ensure(n.slice, n.client, n.machine, domain, resourceslice.OwnerReference(*owner), devices, sameDevices)
	if err != nil {
		return err
	}
	if result.Action != resourceslice.Unchanged && result.Action != resourceslice.Absent {
		n.report("the ResourceSlice was " + strings.ToLower(string(result.Action)) + fmt.Sprintf(", with %d devices", len(devices)))
	}
	return nil
}

// sameDevices ignores what the API server changes in a slice. Without
// that, every pass would write it again. The server sets the time of a
// taint, and it drops allowMultipleAllocations when the feature gate
// DRAConsumableCapacity is off.
func sameDevices(published, current []resourceapi.Device) bool {
	return equality.Semantic.DeepEqual(asSent(published), asSent(current))
}

func asSent(devices []resourceapi.Device) []resourceapi.Device {
	sent := slices.Clone(devices)
	for index := range sent {
		sent[index].AllowMultipleAllocations = nil
		sent[index].Taints = slices.Clone(sent[index].Taints)
		for at := range sent[index].Taints {
			sent[index].Taints[at].TimeAdded = nil
		}
	}
	return sent
}
