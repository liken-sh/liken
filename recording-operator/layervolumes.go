package main

// The volumes that a player shares with the sessions. The player mounts the
// outbox and the archive all the time, and a session has to get them whenever it
// needs them.

import (
	"errors"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/endedpods"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// volumeRetry is the wait before the operator looks again at a claim that keeps
// the player away. No event tells it when somebody creates the claim, or replaces
// it by one with another access mode: it reads single claims by their names,
// because a watch would be about every claim of the cluster.
const volumeRetry = time.Minute

// volumeAnswer is what the operator found out about the claims of a Recorder. It
// is a cache, so that a pass that changes nothing sends no request. Kubernetes
// keeps a claim while the player uses it, and nobody can change the access modes
// of one, so an answer that lets the player run holds as long as the Recorder
// names these claims.
type volumeAnswer struct {
	outbox, archive string
	why             *waiting
	// until is only in an answer with a why.
	until time.Time
}

func (o *operator) volumeClaim(namespace, name string) (*corev1.PersistentVolumeClaim, error) {
	claim, err := apiclient.Get[corev1.PersistentVolumeClaim](o.client, "/api/v1/namespaces/"+namespace+"/persistentvolumeclaims/"+name)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the PersistentVolumeClaim %s: %w", name, err)
	}
	return claim, nil
}

// volumesNotShared returns why the player can't mount the outbox and the
// archive, or nil when it can.
//
// With the access mode ReadWriteOncePod, the player would have the claim, and no
// session could start or be archived. A claim that doesn't exist can come with
// that mode, and the player would be the first to get it.
func (o *operator) volumesNotShared(r *recording.Recorder) (*waiting, error) {
	held, known := o.volumes[r.Metadata.UID]
	outbox, archive := r.Spec.Outbox.ClaimName, r.Spec.Archive.ClaimName
	if known && held.outbox == outbox && held.archive == archive && (held.why == nil || time.Now().Before(held.until)) {
		if held.why != nil {
			o.wakeAt(held.until)
		}
		return held.why, nil
	}
	answer := volumeAnswer{outbox: outbox, archive: archive}
	for _, each := range []struct{ noun, name, missing, alone string }{
		{"outbox", outbox, reasonOutboxMissing, reasonOutboxNotShared},
		{"archive", archive, reasonArchiveMissing, reasonArchiveNotShared},
	} {
		claim, err := o.volumeClaim(r.Metadata.Namespace, each.name)
		if err != nil {
			return nil, err
		}
		if claim == nil {
			answer.why = &waiting{each.missing, fmt.Sprintf("The %s claim %s doesn't exist, so nothing can play the layers of a song. Create it, or correct the name in the Recorder", each.noun, each.name)}
			break
		}
		if slices.Contains(claim.Spec.AccessModes, corev1.ReadWriteOncePod) {
			answer.why = &waiting{each.alone, fmt.Sprintf("The %s claim %s has the access mode ReadWriteOncePod. A player would keep it from every session, so there is none. Use a claim with another access mode", each.noun, each.name)}
			break
		}
	}
	if answer.why != nil {
		answer.until = time.Now().Add(volumeRetry)
		o.wakeAt(answer.until)
	}
	o.volumes[r.Metadata.UID] = answer
	return answer.why, nil
}

// besidePlayer asks the scheduler to put a Job on the node of a player that has
// one of the Job's volumes, when that volume can be on only one node at a time.
// Anywhere else, the Job would wait for the volume as long as the player runs.
//
// It is a preference, because the archive must not wait for a node that is full
// or gone. It returns nil when no player is in the way.
func (o *operator) besidePlayer(wanted *job) *corev1.Affinity {
	mounted := claimsMounted(wanted.Spec.Template.Spec)
	for _, each := range informer.CachedList[pod](o.pods.watch.View()) {
		if each.Namespace != wanted.Namespace || each.Labels[labelComponent] != componentPlayer || each.Spec.NodeName == "" || endedpods.Ended(string(each.Status.Phase)) {
			continue
		}
		for _, name := range claimsMounted(each.Spec) {
			if !slices.Contains(mounted, name) {
				continue
			}
			claim, err := o.volumeClaim(wanted.Namespace, name)
			if err != nil || claim == nil || slices.Contains(claim.Spec.AccessModes, corev1.ReadWriteMany) || slices.Contains(claim.Spec.AccessModes, corev1.ReadOnlyMany) {
				// The Job matters more than its place, so an error is no reason to
				// wait.
				continue
			}
			return &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{PreferredDuringSchedulingIgnoredDuringExecution: []corev1.PreferredSchedulingTerm{{
				Weight: 100,
				Preference: corev1.NodeSelectorTerm{MatchFields: []corev1.NodeSelectorRequirement{{
					Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{each.Spec.NodeName},
				}}},
			}}}}
		}
	}
	return nil
}

func claimsMounted(spec corev1.PodSpec) []string {
	var names []string
	for _, each := range spec.Volumes {
		if each.PersistentVolumeClaim != nil {
			names = append(names, each.PersistentVolumeClaim.ClaimName)
		}
	}
	return names
}
