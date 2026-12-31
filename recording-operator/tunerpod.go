package main

// What the operator does for a Recorder with a tuner, the program that finds the pitch of what
// people play. soundpod.go has the pod, and tunerarguments.go the contract with the program.

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// The request for the processor is what the detector takes with several
	// players on a slow machine. There is no limit, because a throttled tuner
	// would be late. The sound that it keeps is a few megabytes.
	tunerCPU         = "100m"
	tunerMemory      = "64Mi"
	tunerMemoryLimit = "128Mi"
)

var tunerPod = soundPod{
	component: componentTuner, program: "tuner", field: "spec.tuner",
	condition: conditionTunerReady, ready: reasonTunerReady, starting: reasonTunerStarting, unreachable: reasonTunerUnreachable,
	resources: func() corev1.ResourceRequirements {
		return screenResources(tunerCPU, tunerMemory, tunerMemoryLimit)
	},
	wanted:    func(s recording.RecorderSpec) bool { return s.Tunes() != nil },
	playback:  func(s recording.RecorderSpec) string { return s.Tuner.Playback },
	sound:     (*cluster).tunedSound,
	arguments: tunerArguments, read: readTunerArguments,
	address: func(s *recording.RecorderStatus) *string { return &s.TunerAddress },
}

// tunedSound finds the channels of a tuner in the Studio.
func (c *cluster) tunedSound(r *recording.Recorder) (tunerWish, *missing) {
	from, _, unknown := c.selectTracks(r.Metadata.Namespace, r.Spec.Studio, r.Spec.Channels)
	if unknown != nil {
		return tunerWish{}, &missing{*unknown, true}
	}
	channels, wrong, err := tunedChannels(&from, r)
	if err != nil {
		why, ofNames := faultOf(err)
		return tunerWish{}, &missing{why, !ofNames}
	}
	return wishOn(&from, channels, newTunerWish("", channels), wrong)
}
