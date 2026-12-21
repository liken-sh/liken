package main

// The ResourceClaim for a session's interface. The scheduler allocates it
// when it places the recorder's pod, and not before, so the operator
// creates both and then checks which device the claim has.

import (
	"fmt"

	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// claimRequest is the name of the claim's one request, and claimVolume
// the name that the pod gives the claim.
const (
	claimRequest = "source"
	claimVolume  = "source"
	claimSuffix  = "source"
)

// newClaim requests the device that the Studio's selector matched when
// the snapshot was taken. The second selector pins its Source, because
// the Studio's selector could match another interface that somebody
// plugged in since.
//
// The toleration keeps the recorder's pod when the interface disappears.
// Without it, turning off the mixer would evict the pod.
func newClaim(r *recording.Recording) *resourceClaim {
	held := r.Status.Snapshot
	pin := fmt.Sprintf(`device.attributes[%q].?source.orValue("") == %q`, audioDriver, held.Source)
	claim := &resourceClaim{}
	claim.APIVersion, claim.Kind = "resource.k8s.io/v1", "ResourceClaim"
	claim.ObjectMeta = childMeta(r, claimSuffix, componentRecorder)
	claim.Spec.Devices.Requests = []resourceapi.DeviceRequest{{
		Name: claimRequest,
		Exactly: &resourceapi.ExactDeviceRequest{
			DeviceClassName: held.Class,
			AllocationMode:  resourceapi.DeviceAllocationModeExactCount,
			Count:           1,
			Selectors: []resourceapi.DeviceSelector{
				{CEL: &resourceapi.CELDeviceSelector{Expression: held.Selector}},
				{CEL: &resourceapi.CELDeviceSelector{Expression: pin}},
			},
			Tolerations: []resourceapi.DeviceToleration{{
				Key: disconnectedTaint, Operator: resourceapi.DeviceTolerationOpExists, Effect: resourceapi.DeviceTaintEffectNoExecute,
			}},
		},
	}}
	return claim
}

// ensureClaim creates the claim unless it exists. It returns what the
// session waits for when another object has the claim's name.
func (o *operator) ensureClaim(r *recording.Recording) (*resourceClaim, *waiting, error) {
	wanted := newClaim(r)
	held, err := o.claims.get(wanted.Namespace, wanted.Name)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the ResourceClaim: %w", err)
	}
	if held == nil {
		if created, err := o.claims.create(wanted); err != nil {
			return nil, nil, fmt.Errorf("creating the ResourceClaim: %w", err)
		} else if created {
			return wanted, nil, nil
		}
		if held, err = o.claims.get(wanted.Namespace, wanted.Name); err != nil || held == nil {
			return nil, nil, fmt.Errorf("reading the ResourceClaim %s that exists: %w", wanted.Name, err)
		}
	}
	if !belongs(held.ObjectMeta, r) {
		return nil, nameTaken("ResourceClaim", held.Name), nil
	}
	return held, nil, nil
}

func nameTaken(kind, name string) *waiting {
	return &waiting{reasonNameTaken, fmt.Sprintf("The %s %s belongs to something else, and this Recording needs the name. Delete it if nothing uses it", kind, name)}
}

// allocated returns the device that the scheduler gave the claim, as
// driver/pool/device, and whether it is the Source's. It returns an empty
// name while the claim has no device.
func allocated(claim *resourceClaim, source string) (device string, matches bool) {
	if claim == nil || claim.Status.Allocation == nil || len(claim.Status.Allocation.Devices.Results) == 0 {
		return "", false
	}
	result := claim.Status.Allocation.Devices.Results[0]
	return result.Driver + "/" + result.Pool + "/" + result.Device, result.Driver == audioDriver && result.Device == source
}
