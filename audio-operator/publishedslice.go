package main

// The slice on the API server outlives the operator that wrote it. A
// pass needs its devices in two cases. When BlueZ has not responded
// since the operator started, the slice lists the speakers that were
// paired. And the slice can list devices that are gone and that no
// other device replaces.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

// readPublishedSlice returns the slice that this node last published,
// or an empty slice when there is none.
func readPublishedSlice(client *apiclient.Client, nodeName string) (*ResourceSlice, error) {
	slice, err := apiclient.Get[ResourceSlice](client, ResourceSlicesPath+"/"+sliceName(nodeName))
	if errors.Is(err, apiclient.ErrNotFound) {
		return &ResourceSlice{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the slice this node last published: %w", err)
	}
	return slice, nil
}

// publishedDevices returns lastPublished, and reads the slice from the
// API server when this process has not written or read it yet. It tries
// a failed read once more, because the next pass can be
// backstopInterval away.
func (r *reconciler) publishedDevices(ctx context.Context) ([]SliceDevice, error) {
	if r.lastPublished != nil {
		return r.lastPublished, nil
	}
	slice, err := readPublishedSlice(r.client, r.nodeName)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if !waitToRetry(ctx) {
			return nil, err
		}
		if slice, err = readPublishedSlice(r.client, r.nodeName); err != nil {
			return nil, err
		}
	}
	r.lastPublished = append([]SliceDevice{}, slice.Spec.Devices...)
	return r.lastPublished, nil
}

// publishedSpeakers returns the speakers among a slice's devices, in the
// form that a read of BlueZ returns.
func publishedSpeakers(devices []SliceDevice) map[string]speaker {
	speakers := map[string]speaker{}
	for _, device := range devices {
		address, isSpeaker := speakerFromDeviceName(device.Name)
		if !isSpeaker {
			continue
		}
		paired := speaker{}
		if name := device.Attributes["name"].String; name != nil {
			paired.Name = *name
		}
		if connected := device.Attributes["connected"].Bool; connected != nil {
			paired.Connected = *connected
		}
		speakers[address] = paired
	}
	return speakers
}

// withGoneDevices returns the devices that the slice must list: the
// ones that this pass found, and the published ones that are gone and
// must stay. The taints of goneDevice evict the pods that hold those,
// and keep new claims off them. It returns none when the slice must
// stay as it is.
//
// An output of a card is gone when the claim has no PCM device. The pod
// was then replaced while the card was away, and the output stays in the
// slice, because the kubelet retries a claim on a missing device with no
// limit. When outputs has only endpoints that nameEndpoints refused, a
// published output can be one of them, and it stays as it is.
//
// A speaker is gone when BlueZ responds and does not report it. It
// leaves the slice, unless the pass found no other device: the operator
// never deletes the slice, so the slice then keeps the speaker.
//
// Each pass returns the same list for the same reads, so
// EnsureResourceSlice compares it with the watch's copy of the slice,
// and repairs an edit by another writer. It also creates the slice when
// there is none, and the kubelet deletes the slice when the kubelet
// starts. An output that stays as it is has no taint for being gone, so
// a slice made again with it would offer it to new claims. So once
// nothing in such a list differs from lastPublished, the pass returns
// none.
func (r *reconciler) withGoneDevices(ctx context.Context, found []SliceDevice, outputs []alsaEndpoint) ([]SliceDevice, error) {
	if len(found) > 0 && len(outputs) > 0 {
		return found, nil
	}
	if len(found) == 0 && (r.speakers == nil || r.speakerFailure) {
		return nil, nil
	}
	published, err := r.publishedDevices(ctx)
	if err != nil {
		return nil, err
	}
	devices := slices.Clone(found)
	untouched := false
	for _, device := range published {
		_, isSpeaker := speakerFromDeviceName(device.Name)
		switch {
		case isSpeaker && len(found) > 0:
		case isSpeaker || len(outputs) == 0:
			devices = append(devices, goneDevice(device))
		default:
			devices = append(devices, device)
			untouched = true
		}
	}
	sortDevices(devices)
	if untouched && sameDevices(devices, published) {
		return nil, nil
	}
	return devices, nil
}

// goneDevice returns the device as sliceDevices publishes a speaker
// that is switched off: not connected, and with no PipeWire node.
func goneDevice(device SliceDevice) SliceDevice {
	device.Attributes = maps.Clone(device.Attributes)
	for _, name := range []string{nodeNameAttribute, "codec", "codecs"} {
		delete(device.Attributes, name)
	}
	if _, isSpeaker := device.Attributes["connected"]; isSpeaker {
		device.Attributes["connected"] = AttrBool(false)
	}
	device.Taints = []DeviceTaint{
		{Key: disconnectedTaint, Effect: "NoExecute"},
		{Key: noSinkTaint, Effect: "NoSchedule"},
	}
	return device
}
