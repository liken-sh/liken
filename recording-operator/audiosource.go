package main

// The Source kind of audio-operator, with only the fields that this
// operator reads. audio-operator's own types are in its main package,
// which no other program can import.

import (
	"fmt"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

const (
	// audioDriver is the DRA driver whose devices are Sources and Sinks.
	// The name of a device is also the name of its Source.
	audioDriver = "audio.liken.sh"

	// disconnectedTaint is the taint of a device that has no PipeWire node,
	// such as a mixer that is off.
	disconnectedTaint = audioDriver + "/disconnected"

	conditionReady = "Ready"

	// unity is the volume, in percent, that leaves the samples as they
	// are.
	unity = 100
)

type audioSource struct {
	Metadata struct {
		Name string `json:"name"`
		UID  string `json:"uid,omitempty"`
	} `json:"metadata"`
	Status struct {
		// Observed has what PipeWire does to the samples. Each field is
		// nil while the node is idle and audio-operator has written no
		// level to it.
		Observed struct {
			Volume *int  `json:"volume,omitempty"`
			Mute   *bool `json:"mute,omitempty"`
		} `json:"observed,omitzero"`
		// NodeName is the name of the PipeWire node.
		NodeName   string                 `json:"nodeName,omitempty"`
		Conditions []conditions.Condition `json:"conditions,omitempty"`
	} `json:"status,omitempty"`
}

// ready returns the Source's Ready condition. A Source that has no such
// condition yet is not ready.
func (s audioSource) ready() conditions.Condition {
	ready, found := conditions.Find(s.Status.Conditions, conditionReady)
	if !found {
		return conditions.Condition{Type: conditionReady, Status: conditions.Unknown, Message: "audio-operator hasn't reported it yet"}
	}
	return ready
}

// altered returns why the Source's samples differ from the interface's,
// and nil when they don't. The recorder can't tell a muted Source from a
// quiet room, so only this shows a mute.
//
// An absent value counts as unmuted and at unity. audio-operator writes a
// level only when the Source's spec declares one, and its session manager
// restores none, so an idle node without a value has PipeWire's defaults.
// Once the recorder streams from the node, PipeWire reports the real
// values, so a wrong assumption shows up here during the session.
func (s audioSource) altered() *waiting {
	if mute := s.Status.Observed.Mute; mute != nil && *mute {
		return &waiting{reasonSourceMuted, fmt.Sprintf("The Source %s is muted, so its samples are silence. Set its spec.mute to false", s.Metadata.Name)}
	}
	if volume := s.Status.Observed.Volume; volume != nil && *volume != unity {
		return &waiting{reasonSourceVolumeNotUnity, fmt.Sprintf("The Source %s has the volume %d%%, which scales every sample. Set its spec.volume to %d",
			s.Metadata.Name, *volume, unity)}
	}
	return nil
}
