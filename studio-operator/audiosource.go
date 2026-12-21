package main

// The Source kind of audio-operator, with only the fields that this
// operator reads. audio-operator's own types are in its main package,
// which no other program can import.

import "github.com/liken-sh/liken/kubernetes/conditions"

const (
	// audioDriver is the DRA driver whose devices are Sources and Sinks.
	audioDriver = "audio.liken.sh"

	// sourceAttribute is the attribute that names a device's Source. A
	// playback device has the attribute `sink` instead.
	sourceAttribute = "source"
)

type audioSource struct {
	Metadata struct {
		Name string `json:"name"`
		UID  string `json:"uid,omitempty"`
	} `json:"metadata"`
	Status struct {
		Node       string                 `json:"node,omitempty"`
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
