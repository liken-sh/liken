package main

// The MIDI ports of a recorder's pod. They are in a ResourceClaim of their
// own, and the audio never waits for it.
//
// Two rules make that true. The operator claims only the ports that exist
// when it creates the pod, and a claim that the API server refuses is left
// out. A pod that can't start with its claim in midiPatience is replaced
// by one without it, for example when a cable was pulled at that moment, or
// when the machine has no free virtual cable. A recorder that runs is never
// replaced for its MIDI ports.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	resourceapi "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	midiVolume = "midi"
	midiSuffix = "midi"

	// midiPatience is how long a pod with a claim for MIDI can take to get
	// past the scheduler, and then past the kubelet's preparation of its
	// devices. Both take a second or two on a machine that isn't busy. The
	// time that the kubelet needs to pull the image doesn't count.
	midiPatience = 10 * time.Second
)

// portRequest is a request for one MIDI port.
func portRequest(name, class, selector string) resourceapi.DeviceRequest {
	return resourceapi.DeviceRequest{
		Name: name,
		Exactly: &resourceapi.ExactDeviceRequest{
			DeviceClassName: class, AllocationMode: resourceapi.DeviceAllocationModeExactCount, Count: 1,
			Selectors: []resourceapi.DeviceSelector{{CEL: &resourceapi.CELDeviceSelector{Expression: selector}}},
		},
	}
}

// newMIDIClaim requests the ports for a recorder's pod. A claim can't
// change, so its name has a hash of the ports, and the next pod of the
// session can have others. midiPorts are the MidiPorts that they are now. They
// are in the hash too, because an allocated claim keeps a device that is gone.
func newMIDIClaim(r *recording.Recording, ports []recording.Port, midiPorts []string) *resourceClaim {
	claim := &resourceClaim{}
	claim.APIVersion, claim.Kind = "resource.k8s.io/v1", "ResourceClaim"
	for _, port := range distinct(ports) {
		claim.Spec.Devices.Requests = append(claim.Spec.Devices.Requests, portRequest(port.Request, port.Class, port.Selector))
	}
	claim.ObjectMeta = childMeta(r, midiSuffix+"-"+hashOf([]any{claim.Spec, midiPorts}), componentRecorder)
	return claim
}

// claimPorts creates the claim for the ports that exist now, and returns
// its name. An empty name means that the pod starts without MIDI. The error
// says why there is no claim although there are ports, and nothing waits
// for it.
func (o *operator) claimPorts(r *recording.Recording, c *cluster) (string, []recording.Port, error) {
	if gaveUp(r) {
		return "", nil, nil
	}
	ports, midiPorts := c.portsNow(r)
	if len(ports) == 0 {
		return "", nil, nil
	}
	wanted := newMIDIClaim(r, ports, midiPorts)
	held, err := o.claims.get(wanted.Namespace, wanted.Name)
	if err == nil && held == nil {
		var created bool
		if created, err = o.claims.create(wanted); err == nil && !created {
			err = errors.New(nameTaken("ResourceClaim", wanted.Name).message)
		}
	}
	switch {
	case err != nil:
		return "", nil, err
	case held != nil && !belongs(held.ObjectMeta, r):
		return "", nil, errors.New(nameTaken("ResourceClaim", held.Name).message)
	case held != nil && held.DeletionTimestamp != nil:
		return "", nil, fmt.Errorf("the ResourceClaim %s is being deleted", held.Name)
	}
	return wanted.Name, ports, nil
}

// claimedRequests returns the requests for MIDI that a recorder's pod has.
func claimedRequests(p *pod) []string {
	var requests []string
	for _, container := range p.Spec.Containers {
		for _, claim := range container.Resources.Claims {
			if claim.Name == midiVolume {
				requests = append(requests, claim.Request)
			}
		}
	}
	return requests
}

// imageReasons has the reasons of a container that waits for its image. The
// claims are ready by then, so another pod would wait for it too.
var imageReasons = map[string]bool{"ErrImagePull": true, "ImagePullBackOff": true, "InvalidImageName": true, "ErrImageNeverPull": true, "RegistryUnavailable": true, "ImageInspectError": true}

// stuckOnMIDI returns why a pod with a claim for MIDI doesn't start, once
// midiPatience has passed. It returns an empty string for a pod that runs,
// that has more time, or that waits for something else.
//
// The scheduler places all claims of a pod together, and doesn't say which
// one fails. While the Source isn't ready, no pod could start, and one
// without MIDI would only lose the notes. So the time counts from the
// moment when the Source is ready.
func (o *operator) stuckOnMIDI(r *recording.Recording, c *cluster, p *pod) string {
	if len(claimedRequests(p)) == 0 {
		return ""
	}
	status := recorderStatus(p)
	if status.State.Running != nil || status.State.Terminated != nil {
		return ""
	}
	since, why := time.Time{}, ""
	if p.Spec.NodeName == "" {
		source, found := c.sources[r.Status.Snapshot.Source]
		ready := source.ready()
		if !found || ready.Status != conditions.True {
			return ""
		}
		since = later(p.CreationTimestamp.Time, ready.LastTransitionTime)
		why = "the scheduler can't place it"
		if message := unscheduled(p); message != "" {
			why += ": " + message
		}
	} else {
		hold := status.State.Waiting
		if hold == nil {
			// The kubelet hasn't seen the pod. It wouldn't start another one
			// either, and only the kubelet can say that no container runs.
			return ""
		}
		reason := hold.Reason
		why = strings.TrimSuffix(fmt.Sprintf("its container can't start: %s: %s", hold.Reason, hold.Message), ": ")
		if imageReasons[reason] || reason == "CrashLoopBackOff" || startingReasons[reason] && podCondition(p, corev1.PodReadyToStartContainers).Status == corev1.ConditionTrue {
			// The kubelet mounts the volumes and prepares every claim before it makes the pod ready
			// to start containers, and pulls the image after that.
			return ""
		}
		if startingReasons[reason] {
			why = "the kubelet hasn't prepared its volumes and devices. Often no virtual cable is free"
		}
		since = later(p.CreationTimestamp.Time, podCondition(p, corev1.PodScheduled).LastTransitionTime.Time)
		if last := status.LastTerminationState.Terminated; last != nil {
			since = later(since, last.FinishedAt.Time)
		}
	}
	if due := since.Add(midiPatience); time.Now().Before(due) {
		o.wakeAt(due)
		return ""
	}
	return why
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func podCondition(p *pod, kind corev1.PodConditionType) corev1.PodCondition {
	if at := slices.IndexFunc(p.Status.Conditions, func(c corev1.PodCondition) bool { return c.Type == kind }); at >= 0 {
		return p.Status.Conditions[at]
	}
	return corev1.PodCondition{}
}

// dropMIDI deletes a pod that can't start with its claim for MIDI. The
// condition comes first, because startRecorder reads there that the next
// pod gets no such claim, also when another process of the operator creates
// it.
//
// The deletion doesn't wait for the kubelet. A driver that doesn't answer
// can keep a pod in its deletion for as long as it is away, and the next
// pod has the same name. No container runs in the pod. If one started at
// this very moment, the version in the request is an old one, or the lock
// on the session's directory keeps the next recorder waiting until the
// kubelet has stopped it.
func (o *operator) dropMIDI(r *recording.Recording, p *pod, why string) error {
	message := fmt.Sprintf("The session goes on without notes, because the pod %s with the MIDI ports didn't start in %s: %s", p.Name, midiPatience, why)
	if err := o.update(r, nil, notesCaptured(conditions.False, waiting{reasonPortsNotReady, message})); err != nil {
		return err
	}
	removed, err := o.pods.removeNow(p.ObjectMeta)
	if err != nil {
		return fmt.Errorf("deleting the recorder's pod that waits for MIDI ports: %w", err)
	}
	if removed && p.Spec.NodeName == "" && r.Status.Recorder != recording.RecorderStarted {
		return o.setRecorder(r, "")
	}
	return nil
}

// gaveUp reports whether an earlier pod of the session couldn't start with
// its MIDI ports. The session then stays without them until it ends,
// because a second try would delay the audio again.
func gaveUp(r *recording.Recording) bool {
	held, _ := conditions.Find(r.Status.Conditions, conditionNotesCaptured)
	return held.Reason == reasonPortsNotReady
}

// removeMIDIClaims deletes the claims for MIDI of a session that ended. Every pass
// calls it for each of those, which can be hundreds.
func (o *operator) removeMIDIClaims(r *recording.Recording) error {
	for _, each := range o.claimCopies.list(o.watched.claims.View()) {
		if each.Name == childName(r, claimSuffix) || !belongs(each.ObjectMeta, r) || each.DeletionTimestamp != nil {
			continue
		}
		if err := o.claims.remove(each.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
			return fmt.Errorf("deleting the ResourceClaim %s: %w", each.Name, err)
		}
	}
	return nil
}

// portNames lists ports for a message, each with its instrument.
func portNames(r *recording.Recording, matches func(recording.Port) bool) string {
	var names []string
	for _, instrument := range r.Status.Snapshot.Instruments {
		for _, port := range instrument.Ports {
			if matches(port) {
				names = append(names, port.Name+" of "+instrument.Name)
			}
		}
	}
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(a, b) })
	return strings.Join(names, ", ")
}
