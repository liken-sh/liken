package main

// This file writes the node's audio devices to the API server as one
// ResourceSlice under this operator's driver name. liken publishes the
// node's sound card in its own slice under the driver liken.sh. The two
// cannot collide, because a device is identified by
// <driver>/<pool>/<device>, and each slice name ends with its driver
// name: <node>-liken.sh and <node>-audio.liken.sh.
//
// The structs below have only the fields of the upstream ResourceSlice
// API that this operator writes.
//
// Every device is in one slice, so a change is one write that
// increments pool.generation, and a reader never sees a pool that is
// half written.

import (
	"errors"
	"reflect"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/resourceslice"
)

// DriverName is this operator's DRA driver name. A driver name is a DNS
// name, and the name of a device operator is <domain>.liken.sh.
const DriverName = "audio.liken.sh"

// ResourceSlicesPath is the API path of the ResourceSlice collection.
// ResourceSlices are cluster-scoped, so the path has no namespace.
const ResourceSlicesPath = resourceslice.Path

// maxSliceDevices is the API limit on devices in one slice when any
// device has a taint. A slice with no taints can hold 128, but this
// operator taints every device that cannot play.
const maxSliceDevices = 64

// maxAttributeLength is the API limit on the length of a string
// attribute.
const maxAttributeLength = 64

type ResourceSlice = resourceslice.Slice[SliceDevice]
type ResourceSliceMeta = resourceslice.Meta
type OwnerReference = resourceslice.OwnerReference
type ResourceSliceSpec = resourceslice.Spec[SliceDevice]
type ResourcePool = resourceslice.Pool

// SliceDevice is one claimable endpoint. Name must be a DNS label that
// is unique within the pool. A selector reads an attribute name with no
// domain under the driver's domain, as
// device.attributes["audio.liken.sh"].connectionType.
//
// AllowMultipleAllocations and Capacity are set together, and only on
// an endpoint whose resource declares a share count (shares.go).
type SliceDevice struct {
	Name                     string                     `json:"name"`
	Attributes               map[string]DeviceAttribute `json:"attributes,omitempty"`
	Capacity                 map[string]DeviceCapacity  `json:"capacity,omitempty"`
	AllowMultipleAllocations *bool                      `json:"allowMultipleAllocations,omitempty"`
	Taints                   []DeviceTaint              `json:"taints,omitempty"`
}

// DeviceCapacity is a quantity string. The operator sets no request
// policy, so a claim that does not request the capacity consumes all of
// it.
type DeviceCapacity struct {
	Value string `json:"value"`
}

// DeviceAttribute has exactly one of its fields set.
type DeviceAttribute struct {
	Bool    *bool   `json:"bool,omitempty"`
	Int     *int64  `json:"int,omitempty"`
	String  *string `json:"string,omitempty"`
	Version *string `json:"version,omitempty"`
}

// DeviceTaint keeps new claims off a device. With the NoExecute effect
// it also evicts the pods whose claims already hold the device.
//
// The API server sets TimeAdded on create or update when it is empty.
// This operator never sets it, and sameDevices ignores it.
type DeviceTaint struct {
	Key       string `json:"key"`
	Value     string `json:"value,omitempty"`
	Effect    string `json:"effect"`
	TimeAdded string `json:"timeAdded,omitempty"`
}

func AttrString(s string) DeviceAttribute { return DeviceAttribute{String: &s} }

func AttrInt(i int64) DeviceAttribute { return DeviceAttribute{Int: &i} }

func AttrBool(b bool) DeviceAttribute { return DeviceAttribute{Bool: &b} }

// sameDevices reports whether the published devices equal the devices
// that this pass computed, so the pass can skip the write. It ignores
// TimeAdded, because the API server sets it on every stored taint, and
// a plain comparison would make every pass write the slice. Each
// ResourceSlice write wakes every DRA-pending pod in the cluster.
func sameDevices(published, current []SliceDevice) bool {
	return reflect.DeepEqual(withoutTimeAdded(published), withoutTimeAdded(current))
}

// withoutTimeAdded returns a copy of devices with TimeAdded cleared and
// with each empty taint list, attribute map, and capacity map set to
// nil, because reflect.DeepEqual finds an empty value different from
// nil. It copies the taints, so the caller's devices are not changed.
func withoutTimeAdded(devices []SliceDevice) []SliceDevice {
	out := make([]SliceDevice, len(devices))
	for i, device := range devices {
		out[i] = device
		out[i].Taints = make([]DeviceTaint, len(device.Taints))
		for j, taint := range device.Taints {
			taint.TimeAdded = ""
			out[i].Taints[j] = taint
		}
		if len(device.Taints) == 0 {
			out[i].Taints = nil
		}
		if len(device.Attributes) == 0 {
			out[i].Attributes = nil
		}
		if len(device.Capacity) == 0 {
			out[i].Capacity = nil
		}
	}
	return out
}

// ErrNoDevices is returned for an empty device list. resourceslice.Ensure
// deletes the slice for an empty list, and this operator never deletes
// it, because prepared claims can still name its devices.
var ErrNoDevices = errors.New("refusing to publish an empty inventory")

// EnsureResourceSlice creates the slice when none exists, replaces it
// when the devices changed, and writes nothing otherwise.
//
// The operator never deletes the slice, not even on shutdown, because
// prepared claims outlive the operator's pod. A running consumer keeps
// its socket mount, and the next operator pod's prepare call reads an
// allocation that still names these devices. The Node owns the slice,
// so the garbage collector deletes the slice with the Node. The kubelet
// deletes it when it starts, and 30 seconds after the operator's plugin
// goes away (defaultWipingDelay in pkg/kubelet/cm/dra/manager.go).
//
// The replace sends the resourceVersion from the read, so a concurrent
// write makes this one fail with apiclient.ErrConflict instead of
// overwriting it. The next pass reads and writes again.
func EnsureResourceSlice(watch *resourceslice.Watch, c *apiclient.Client, nodeName string, owner OwnerReference, devices []SliceDevice) error {
	if len(devices) == 0 {
		return ErrNoDevices
	}
	result, err := resourceslice.Ensure(watch, c, nodeName, DriverName, owner, devices, sameDevices)
	if err != nil {
		return err
	}
	switch result.Action {
	case resourceslice.Created:
		sliceLog.created(result.Generation, devices)
	case resourceslice.Updated:
		sliceLog.wrote(result.Generation, result.Previous, devices)
	case resourceslice.Unchanged:
		sliceLog.unchangedSlice(result.Generation, devices)
	}
	return nil
}

func sliceName(nodeName string) string {
	return nodeName + "-" + DriverName
}

type nodeObject struct {
	Metadata struct {
		Name string `json:"name"`
		UID  string `json:"uid"`
	} `json:"metadata"`
}

func NodeOwner(c *apiclient.Client, nodeName string) (OwnerReference, error) {
	node, err := apiclient.Get[nodeObject](c, "/api/v1/nodes/"+nodeName)
	if err != nil {
		return OwnerReference{}, err
	}
	return OwnerReference{
		APIVersion: "v1",
		Kind:       "Node",
		Name:       node.Metadata.Name,
		UID:        node.Metadata.UID,
	}, nil
}
