package main

// What a person asks of a session through its metadata, and the finalizer
// that keeps a Recording until its audio is safe.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/memo"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// annotationRetryArchive starts another archive Job at once. The
	// operator ignores its value and removes it.
	annotationRetryArchive = recording.APIGroup + "/retry-archive"

	// annotationDiscardAudio with the value true lets a deleted Recording
	// go without an archive, and deletes its audio.
	annotationDiscardAudio = recording.APIGroup + "/discard-audio"

	// audioFinalizer holds a deleted Recording until its audio is archived
	// or discarded.
	audioFinalizer = recording.APIGroup + "/audio"

	mergePatchType = "application/merge-patch+json"
)

func deleting(r *recording.Recording) bool { return r.Metadata.DeletionTimestamp != nil }

func hasFinalizer(r *recording.Recording) bool {
	return slices.Contains(r.Metadata.Finalizers, audioFinalizer)
}

func (o *operator) addFinalizer(r *recording.Recording) error {
	if hasFinalizer(r) {
		return nil
	}
	return o.patchFinalizers(r, append(slices.Clone(r.Metadata.Finalizers), audioFinalizer))
}

func (o *operator) removeFinalizer(r *recording.Recording) error {
	if !hasFinalizer(r) {
		return nil
	}
	err := o.patchFinalizers(r, slices.DeleteFunc(slices.Clone(r.Metadata.Finalizers), func(name string) bool { return name == audioFinalizer }))
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return err
}

// patchFinalizers sends the whole list with the resourceVersion that it
// was read at. When someone else changed the finalizers since, the API
// server refuses the patch, and the next pass sends one for the new list.
func (o *operator) patchFinalizers(r *recording.Recording, finalizers []string) error {
	return o.patch(r, "finalizers", map[string]any{"resourceVersion": r.Metadata.ResourceVersion, "finalizers": finalizers})
}

// patch merges metadata into the Recording, and stores the API server's
// answer in r.
func (o *operator) patch(r *recording.Recording, what string, metadata map[string]any) error {
	body, _ := json.Marshal(map[string]any{"metadata": metadata})
	patched, err := memo.Written[recording.Recording](o.recordings, memo.Key(&r.Metadata), func() (*recording.Recording, error) {
		answer := &recording.Recording{}
		return answer, o.client.Request(http.MethodPatch, recording.Path(r.Metadata.Namespace, r.Metadata.Name), mergePatchType, body, answer)
	})
	if err != nil {
		return fmt.Errorf("changing the %s: %w", what, err)
	}
	*r = *patched
	return nil
}

// retryWhenAsked forgets the last failure when a person set the
// annotation, so the next Job starts now. The status comes first. An
// operator that restarts between the two writes finds the annotation
// again, and starts the same Job.
func (o *operator) retryWhenAsked(r *recording.Recording) error {
	if _, asked := r.Metadata.Annotations[annotationRetryArchive]; !asked {
		return nil
	}
	delete(o.refusals, r.Metadata.UID)
	if r.Status.Archive.Failure != nil {
		why := waiting{reasonCopying, "A new Job starts, because of the annotation " + annotationRetryArchive}
		if err := o.update(r, func(s *recording.Status) { s.Archive.Failure = nil }, archived(conditions.False, why)); err != nil {
			return err
		}
	}
	return o.clearRetry(r)
}

func (o *operator) clearRetry(r *recording.Recording) error {
	if _, asked := r.Metadata.Annotations[annotationRetryArchive]; !asked {
		return nil
	}
	return o.patch(r, "annotation "+annotationRetryArchive, map[string]any{"annotations": map[string]any{annotationRetryArchive: nil}})
}

// discard deletes the audio of a Recording that a person deleted and
// doesn't want archived. An archive Job that has started could still be
// writing, so its pods have to be gone first.
func (o *operator) discard(r *recording.Recording) error {
	if r.Status.Archive.Markers != "" {
		// The archive has every track, so the outbox has nothing to delete.
		return o.removeFinalizer(r)
	}
	archive, err := o.jobs.get(r.Metadata.Namespace, childName(r, commandArchive))
	if err != nil {
		return fmt.Errorf("reading the archive Job: %w", err)
	}
	if archive != nil && belongs(archive.ObjectMeta, r) {
		return o.removeJob(archive)
	}
	lost, err := o.outboxLost(r)
	if err != nil {
		return err
	}
	if lost {
		o.log("the outbox claim %s/%s doesn't exist, so the Recording %s has no audio left to discard", r.Metadata.Namespace, r.Spec.Outbox.ClaimName, r.Metadata.Name)
		return o.removeFinalizer(r)
	}
	result, err := o.runJob(r, commandDiscard, recorderSession(r, nil))
	if err != nil || result == nil {
		return err
	}
	return o.removeFinalizer(r)
}
