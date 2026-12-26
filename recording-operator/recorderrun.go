package main

// How far the recorder of a session got, in status.recorder. A session
// whose recorder never ran has no audio, and so nothing to archive. That
// matters when the outbox claim doesn't exist: the scheduler then refuses
// the recorder's pod, and it would refuse a Job's pod for the same reason.
//
// The status must never say that no recorder ran when one could have. So
// when the operator didn't see how a pod ended, it assumes that the pod
// ran.

import (
	"fmt"
	"net"
	"slices"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
)

func (o *operator) setRecorder(r *recording.Recording, run recording.RecorderRun) error {
	if r.Status.Recorder == run {
		return nil
	}
	return o.update(r, func(s *recording.Status) { s.Recorder = run })
}

// noteRecorder writes what an existing pod says.
func (o *operator) noteRecorder(r *recording.Recording, p *pod) error {
	if ran(p) {
		return o.setRecorder(r, recording.RecorderStarted)
	}
	if r.Status.Recorder == "" {
		return o.setRecorder(r, recording.RecorderCreated)
	}
	return nil
}

// noteLostPod handles a pod that is gone although the operator didn't
// delete it, or deleted it before it saw the end.
func (o *operator) noteLostPod(r *recording.Recording) error {
	if r.Status.Recorder == "" {
		return nil
	}
	return o.setRecorder(r, recording.RecorderStarted)
}

// noteEndedPod handles a pod in a final phase, whose containers can't
// start any more.
func (o *operator) noteEndedPod(r *recording.Recording, ended *pod) error {
	if ran(ended) {
		return o.setRecorder(r, recording.RecorderStarted)
	}
	if r.Status.Recorder == recording.RecorderCreated {
		return o.setRecorder(r, "")
	}
	return nil
}

// recorderAddress returns where the recorder of a pod listens, or an empty
// string when none does.
func recorderAddress(p *pod) string {
	if p.Status.Phase != corev1.PodRunning || p.Status.PodIP == "" {
		return ""
	}
	return net.JoinHostPort(p.Status.PodIP, strconv.Itoa(statePort))
}

// noteAddress writes the address of the recorder's pod and the MIDI ports
// that it has, or removes them when the pod is gone.
func (o *operator) noteAddress(r *recording.Recording, p *pod) error {
	address, ports := "", []string(nil)
	if p != nil && belongs(p.ObjectMeta, r) {
		address = recorderAddress(p)
	}
	if address != "" {
		ports = claimedRequests(p)
	}
	if r.Status.RecorderAddress == address && slices.Equal(r.Status.RecorderPorts, ports) {
		return nil
	}
	return o.update(r, func(s *recording.Status) { s.RecorderAddress, s.RecorderPorts = address, ports })
}

// ran reports whether the recorder's container has started in a pod.
func ran(p *pod) bool {
	status := recorderStatus(p)
	return status.State.Running != nil || status.State.Terminated != nil || status.LastTerminationState.Terminated != nil || status.RestartCount > 0
}

// removeRecorder deletes the recorder's pod of a session that ended.
func (o *operator) removeRecorder(r *recording.Recording, p *pod) error {
	if p.Spec.NodeName == "" && r.Status.Recorder != recording.RecorderStarted {
		// The scheduler can place the pod at this moment. The deletion
		// applies only to the version without a node, and otherwise the
		// watch brings the new version and the next pass.
		removed, err := o.pods.removeUnchanged(p.ObjectMeta)
		if err != nil {
			return fmt.Errorf("deleting the recorder's pod: %w", err)
		}
		if !removed {
			return nil
		}
		return o.setRecorder(r, "")
	}
	if err := o.noteRecorder(r, p); err != nil {
		return err
	}
	if err := o.pods.remove(p.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
		return fmt.Errorf("deleting the recorder's pod: %w", err)
	}
	return nil
}
