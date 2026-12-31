package main

// How the chord finder reads the sound of a take (takechords.go). Its pod has the outbox,
// read-only, while the Recorder has spec.layers. It never has the archive, because an archive
// that is away must not keep the chords of the live view away.

import (
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// outboxMount is the claim of the outbox, and the only node whose pods can have it.
type outboxMount struct {
	claim string
	// node is empty when any node can have it.
	node string
}

// outboxAnswer is what the operator found out about the outbox of a Recorder. It's a cache, as
// volumeAnswer is.
type outboxAnswer struct {
	claim          string
	usable, onNode bool
	// until is only in an answer that isn't usable.
	until time.Time
}

// outboxFor finds the outbox for the chord finder, which has none without spec.layers. certain is
// false while nobody knows the node that a session runs on.
//
// A claim that only one node can have goes to the node with the audio interface. Anywhere else,
// the finder would keep it from the next session. So the finder can wait when that node is full.
func (o *operator) outboxFor(r *recording.Recorder, c *cluster) (mount outboxMount, certain bool, err error) {
	if r.Spec.PlaysLayers() == nil {
		return outboxMount{}, true, nil
	}
	answer, err := o.outboxOf(r)
	if err != nil || !answer.usable {
		return outboxMount{}, err == nil, err
	}
	if !answer.onNode {
		return outboxMount{claim: answer.claim}, true, nil
	}
	from, tracks, unknown := c.selectTracks(r.Metadata.Namespace, r.Spec.Studio, r.Spec.Channels)
	if unknown != nil {
		return outboxMount{}, false, nil
	}
	source, _ := from.Status.SourceFor(tracks[0].Source)
	if source.Node == "" {
		return outboxMount{}, false, nil
	}
	return outboxMount{answer.claim, source.Node}, true, nil
}

func (o *operator) outboxOf(r *recording.Recorder) (outboxAnswer, error) {
	held, known := o.outboxes[r.Metadata.UID]
	if known && held.claim == r.Spec.Outbox.ClaimName && (held.usable || time.Now().Before(held.until)) {
		if !held.usable {
			o.wakeAt(held.until)
		}
		return held, nil
	}
	claim, err := o.volumeClaim(r.Metadata.Namespace, r.Spec.Outbox.ClaimName)
	if err != nil {
		return outboxAnswer{}, fmt.Errorf("finding the outbox for the chord finder: %w", err)
	}
	answer := outboxAnswer{claim: r.Spec.Outbox.ClaimName}
	if claim != nil {
		has := func(mode corev1.PersistentVolumeAccessMode) bool {
			return slices.Contains(claim.Spec.AccessModes, mode)
		}
		answer.usable, answer.onNode = !has(corev1.ReadWriteOncePod), !has(corev1.ReadWriteMany) && !has(corev1.ReadOnlyMany)
	}
	if !answer.usable {
		answer.until = time.Now().Add(volumeRetry)
		o.wakeAt(answer.until)
	}
	o.outboxes[r.Metadata.UID] = answer
	return answer, nil
}

// add gives the outbox to a pod.
func (m outboxMount) add(spec *corev1.PodSpec) {
	if m.claim == "" {
		return
	}
	spec.Volumes = append(spec.Volumes, claimedVolume(outboxVolume, recording.Volume{ClaimName: m.claim}))
	spec.Containers[0].VolumeMounts = append(spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: outboxVolume, MountPath: outboxPath, ReadOnly: true})
	if m.node != "" {
		spec.Affinity.NodeAffinity = &corev1.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
			MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{m.node}}},
		}}}}
	}
}

// mountIn returns the outbox that a pod has.
func mountIn(spec corev1.PodSpec) (mount outboxMount) {
	for _, each := range spec.Volumes {
		if each.Name == outboxVolume && each.PersistentVolumeClaim != nil {
			mount.claim = each.PersistentVolumeClaim.ClaimName
		}
	}
	if spec.Affinity == nil || spec.Affinity.NodeAffinity == nil || spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		return mount
	}
	for _, term := range spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
		for _, field := range term.MatchFields {
			mount.node = field.Values[0]
		}
	}
	return mount
}
