package main

// What the operator does for a Recorder with spec.chords.inputs, whose chord finder listens to
// them. soundpod.go has the pod. The program is a command of the recorder's image, in recorder/.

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

	healthPath = "/healthz"
)

var chordsPod = soundPod{
	component: componentChords, program: "chord finder", field: "spec.chords",
	condition: conditionChordsReady, ready: reasonChordsReady, starting: reasonChordsStarting, unreachable: reasonChordsUnreachable,
	resources: func() corev1.ResourceRequirements {
		return screenResources(chordsCPU, chordsMemory, chordsMemoryLimit)
	},
	wanted:    recording.RecorderSpec.FindsChords,
	playback:  func(s recording.RecorderSpec) string { return s.Chords.Playback },
	sound:     (*cluster).chordsSound,
	arguments: chordsArguments, read: readChordsArguments,
	files: (*operator).chordsFiles, mount: mountChordsFiles,
	idle: silentInputs, says: (*operator).chordsModelNote,
	address: func(s *recording.RecorderStatus) *string { return &s.ChordsAddress },
}

// chordsFiles finds the net and the outbox of a chord finder.
func (o *operator) chordsFiles(r *recording.Recorder, c *cluster, wish *tunerWish) (err error) {
	if wish.model = ""; r.Spec.ChordsModelImage() != "" {
		wish.model = modelPath
	}
	wish.outbox, err = o.outboxFor(r, c, wish.source)
	return err
}

func mountChordsFiles(spec *corev1.PodSpec, r *recording.Recorder, wish tunerWish) {
	finder := &spec.Containers[0]
	finder.LivenessProbe = chordsProbe()
	if wish.model != "" {
		finder.VolumeMounts = append(finder.VolumeMounts, corev1.VolumeMount{Name: modelVolume, MountPath: wish.model, ReadOnly: true})
		spec.Volumes = append(spec.Volumes, modelFiles(r.Spec.ChordsModelImage()))
	}
	if wish.outbox != "" {
		finder.VolumeMounts = append(finder.VolumeMounts, corev1.VolumeMount{Name: outboxVolume, MountPath: outboxPath, ReadOnly: true})
		spec.Volumes = append(spec.Volumes, claimedVolume(outboxVolume, recording.Volume{ClaimName: wish.outbox}))
	}
}

// chordsProbe restarts a finder that is stuck for half a minute. A busy machine makes it slow,
// so the kubelet waits longer than its usual second.
func chordsProbe() *corev1.Probe {
	return &corev1.Probe{
		ProbeHandler:  corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: healthPath, Port: intstr.FromInt32(statePort)}},
		PeriodSeconds: 10, TimeoutSeconds: 5, FailureThreshold: 3,
	}
}

// chordsSound finds the inputs of a chord finder in the Studio.
func (c *cluster) chordsSound(r *recording.Recorder) (tunerWish, *missing) {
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

// silentInputs is what the condition says when no input has a sound, only notes.
func silentInputs(r *recording.Recorder) string {
	return fmt.Sprintf("None of the inputs has sound, so no chord finder runs. The chords of %s come from its notes", strings.Join(r.Spec.ChordInputs(), " and "))
}
