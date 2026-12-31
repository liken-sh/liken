package main

// What the operator does for a Recorder with a tuner (tunerprogram.go).
// soundpod.go has what a tuner has in common with a chord finder.

import (
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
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
	component: componentTuner, program: "tuner",
	condition: conditionTunerReady, ready: reasonTunerReady, starting: reasonTunerStarting, unreachable: reasonTunerUnreachable,
	resources: func() corev1.ResourceRequirements { return screenResources(tunerCPU, tunerMemory, tunerMemoryLimit) },
	wanted:    func(s recording.RecorderSpec) bool { return s.Tunes() != nil },
	wish:      (*cluster).tunerWish, sources: (*cluster).tunedSources,
	address: func(s *recording.RecorderStatus) *string { return &s.TunerAddress },
}

// tunerWish finds what a tuner has to hear.
func (c *cluster) tunerWish(r *recording.Recorder) (tunerWish, *missing) {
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

// wishOn adds the Source of the channels to a wish. While nobody knows it for certain, the wish
// is only for a program that doesn't exist yet: the Studio's status can still name the Source.
func wishOn(from *studio.Studio, channels []studio.WiredChannel, wish tunerWish, wrong *waiting) (tunerWish, *missing) {
	var why *missing
	if wrong != nil {
		why = &missing{waiting: *wrong}
	}
	if len(channels) == 0 {
		return tunerWish{}, why
	}
	source, err := from.ReadySource(channels[0].Source)
	if err != nil {
		source, _ = from.Status.SourceFor(channels[0].Source)
		why = &missing{waiting{reasonStudioNotReady, sentence(err.Error())}, true}
	}
	if wish.source = source.Source; wish.source == "" {
		return tunerWish{}, why
	}
	return wish, why
}
