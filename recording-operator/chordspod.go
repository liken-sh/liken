package main

// What the operator does for a Recorder whose chord finder listens to the song of
// spec.playAlong (chordsprogram.go). soundpod.go has what it has in common with a tuner.

import (
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	chordsCPU         = "50m"
	chordsMemory      = "32Mi"
	chordsMemoryLimit = "128Mi"
)

var chordsPod = soundPod{
	component: componentChords, program: "chord finder",
	condition: conditionChordsReady, ready: reasonChordsReady, starting: reasonChordsStarting, unreachable: reasonChordsUnreachable,
	resources: func() corev1.ResourceRequirements {
		return screenResources(chordsCPU, chordsMemory, chordsMemoryLimit)
	},
	probe:  chordsProbe,
	wanted: recording.RecorderSpec.FindsChords,
	wish:   (*cluster).chordsWish, sources: (*cluster).phoneSources,
	address: func(s *recording.RecorderStatus) *string { return &s.ChordsAddress },
	model:   recording.RecorderSpec.ChordsModelImage,
	says:    (*operator).chordsModelNote,
}

// chordsProbe restarts a finder that is stuck for half a minute. A busy machine makes it slow,
// so the kubelet waits longer than its usual second.
func chordsProbe() *corev1.Probe {
	return &corev1.Probe{
		ProbeHandler:  corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: healthPath, Port: intstr.FromInt32(statePort)}},
		PeriodSeconds: 10, TimeoutSeconds: 5, FailureThreshold: 3,
	}
}

// chordsWish finds the phone in the Studio. The last names that its status had are good enough
// for a finder that doesn't exist yet, as for a tuner.
func (c *cluster) chordsWish(r *recording.Recorder) (tunerWish, *missing) {
	from, unknown := c.studioNamed(r.Metadata.Namespace, r.Spec.Studio)
	if unknown != nil {
		return tunerWish{}, &missing{*unknown, true}
	}
	name := r.Spec.PlaysAlong().BackingTrack
	if !slices.ContainsFunc(from.Spec.BackingTracks, func(t studio.BackingTrack) bool { return t.Name == name }) {
		return tunerWish{}, &missing{waiting: waiting{reasonBackingTrackNotFound, fmt.Sprintf("The Studio %s has no backing track named %s", r.Spec.Studio, name)}}
	}
	if _, err := from.CurrentBackingTracks(); err != nil {
		return tunerWish{}, &missing{waiting{reasonStudioNotReady, sentence(err.Error())}, true}
	}
	channels := phoneChannels(&from, name)
	if len(channels) == 0 {
		ready, _ := conditions.Find(from.Status.Conditions, studio.ConditionBackingTracksReady)
		return tunerWish{}, &missing{waiting: waiting{reasonBackingTrackNotReady, fmt.Sprintf("The chord finder can't hear the song. The Studio %s says: %s", r.Spec.Studio, ready.Message)}}
	}
	source, _ := from.Status.SourceFor(channels[0].Source)
	if source.Source == "" {
		return tunerWish{}, &missing{waiting{reasonNoSource, fmt.Sprintf("The Studio %s has no Source now for the backing track %s, so the chord finder has nothing to listen to. Check that the audio interface is on", r.Spec.Studio, name)}, true}
	}
	wish := tunerWish{source: source.Source}
	for _, each := range channels {
		wish.channels = append(wish.channels, tunerInput{each.Number, each.Channel})
	}
	return wish, nil
}

func phoneChannels(from *studio.Studio, name string) []studio.BackingChannel {
	for _, each := range from.Status.BackingTracks {
		if each.Name == name {
			return each.Channels
		}
	}
	return nil
}

// phoneSources returns the name of the Source with the phone, or none.
func (c *cluster) phoneSources(r *recording.Recorder) []string {
	from := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	for _, each := range phoneChannels(&from, r.Spec.PlaysAlong().BackingTrack) {
		if source, _ := from.Status.SourceFor(each.Source); source.Source != "" {
			return []string{source.Source}
		}
	}
	return nil
}
