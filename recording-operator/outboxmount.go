package main

// How the chord finder reads the sound of a take. Its pod has the outbox, read-only, while the
// Recorder has spec.layers. It never has the archive, because an archive that is away must not
// keep the chords of the live view away.

import (
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// outboxAnswer is what the operator found out about the outbox of a Recorder. It's a cache, as
// volumeAnswer is.
type outboxAnswer struct {
	claim string
	// onNode says that only the pods of one node can have it at a time.
	usable, onNode bool
	// until is only in an answer that isn't usable.
	until time.Time
}

// outboxFor returns the name of the claim of the outbox for the chord finder, which has none
// without spec.layers. source is what the finder hears, and its pod is on the node of that.
//
// A claim that only one node can have is for the node of the sessions. On another one, which has
// another interface, the finder would keep it from the next session. While the Studio can't
// say where one of the two interfaces is, the finder keeps what it has.
func (o *operator) outboxFor(r *recording.Recorder, c *cluster, source string) (string, error) {
	if r.Spec.PlaysLayers() == nil {
		return "", nil
	}
	answer, err := o.outboxOf(r)
	if err != nil || !answer.usable {
		return "", err
	}
	if !answer.onNode {
		return answer.claim, nil
	}
	from, tracks, unknown := c.selectTracks(r.Metadata.Namespace, r.Spec.Studio, r.Spec.Channels)
	if unknown != nil {
		return o.outboxKept(r)
	}
	records, _ := from.Status.SourceFor(tracks[0].Source)
	hears := machineOf(&from, source)
	if records.Node == "" || hears == "" {
		return o.outboxKept(r)
	}
	if hears != records.Node {
		return "", nil
	}
	return answer.claim, nil
}

// outboxKept returns the claim of the outbox that the pod of the chord finder has now.
func (o *operator) outboxKept(r *recording.Recorder) (string, error) {
	held, err := o.deployments.get(r.Metadata.Namespace, soundPodName(r, componentChords))
	if held == nil || err != nil {
		return "", err
	}
	for _, each := range held.Spec.Template.Spec.Volumes {
		if each.Name == outboxVolume && each.PersistentVolumeClaim != nil {
			return each.PersistentVolumeClaim.ClaimName, nil
		}
	}
	return "", nil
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
