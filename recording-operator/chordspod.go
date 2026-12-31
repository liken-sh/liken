package main

// What the operator does for a Recorder with spec.chords.inputs, whose chord finder
// (chordsprogram.go) listens to them. soundpod.go has what it has in common with a tuner.

import (
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// The request for the processor is for four inputs, one of them with the net, on a busy or
	// a slow machine. There is no limit, because a throttled finder would be late.
	chordsCPU         = "200m"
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
	wish:   (*cluster).chordsWish, sources: (*cluster).chordsSources, idle: (*cluster).silentInputs,
	address: func(s *recording.RecorderStatus) *string { return &s.ChordsAddress },
	model:   recording.RecorderSpec.ChordsModelImage,
	outbox:  (*operator).outboxFor,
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

// chordsWish finds the inputs in the Studio.
func (c *cluster) chordsWish(r *recording.Recorder) (tunerWish, *missing) {
	from, unknown := c.studioNamed(r.Metadata.Namespace, r.Spec.Studio)
	if unknown != nil {
		return tunerWish{}, &missing{*unknown, true}
	}
	inputs, lacks, err := inputsNamed(&from, r.Spec.ChordInputs())
	if err != nil {
		why, _ := faultOf(err)
		return tunerWish{}, &missing{waiting: why}
	}
	var wrong *waiting
	if len(lacks) > 0 {
		wrong = unknownInputs(chordsInputsField, &from, lacks)
	}
	wish, channels, split := tunerWish{}, []studio.WiredChannel(nil), splitChannels(&from, r)
	for _, input := range inputs {
		if len(input.channels) == 0 {
			continue
		}
		next := chordsInput{name: input.name, splits: true}
		for _, each := range input.channels {
			next.numbers = append(next.numbers, each.Number)
			next.splits = next.splits && slices.Contains(split, each.Name)
		}
		wish.inputs, channels = append(wish.inputs, next), append(channels, input.channels...)
	}
	return wishOn(&from, channels, wish, wrong)
}

// splitChannels returns the channels that people hear when they come out of the splitter.
func splitChannels(from *studio.Studio, r *recording.Recorder) []string {
	play := r.Spec.PlaysAlong()
	if play == nil {
		return nil
	}
	for _, each := range from.Spec.BackingTracks {
		if each.Name == play.BackingTrack {
			return each.Channels
		}
	}
	return nil
}

// chordsSources returns the name of the Source with the inputs, or none.
func (c *cluster) chordsSources(r *recording.Recorder) []string {
	if wish, _ := c.chordsWish(r); wish.source != "" {
		return []string{wish.source}
	}
	return nil
}

// silentInputs is what the condition says when no input has a sound, only notes.
func (c *cluster) silentInputs(r *recording.Recorder) string {
	return fmt.Sprintf("None of the inputs has sound, so no chord finder runs. The chords of %s come from its notes", strings.Join(r.Spec.ChordInputs(), " and "))
}
