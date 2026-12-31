package main

// A session that has ended, because a person disarmed the Recording or
// deleted it, or because it reached its limit (timelimit.go). The recorder stops first, and then a Job moves the files to
// the archive.

import (
	"errors"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// finish runs one pass of a session that has ended.
func (o *operator) finish(r *recording.Recording, c *cluster) error {
	delete(o.replaced, r.Metadata.UID)
	// A fault of a second recorder is returned after the session's own steps, which
	// don't wait for it.
	fault := o.stopSeconds(r)
	return errors.Join(o.finishSession(r, c), fault)
}

func (o *operator) finishSession(r *recording.Recording, c *cluster) error {
	stopped, err := o.stopRecorder(r)
	if err != nil || !stopped {
		return err
	}
	if !mayHaveAudio(r) {
		if deleting(r) {
			return o.removeFinalizer(r)
		}
		if err := o.update(r, nil, nothingRecorded(r)...); err != nil {
			return err
		}
		return o.nothingOfSeconds(r)
	}
	if deleting(r) && r.Metadata.Annotations[annotationDiscardAudio] == "true" {
		return o.namespaceGone(r, o.discard(r))
	}
	return o.namespaceGone(r, o.archive(r, c))
}

// stopRecorder deletes the recorder's pod and the claim, and returns true
// when the pod is gone. The recorder writes what it has in memory when
// the pod stops, so the archive must not start before that.
func (o *operator) stopRecorder(r *recording.Recording) (bool, error) {
	running, err := o.pods.get(r.Metadata.Namespace, childName(r, componentRecorder))
	if err != nil {
		return false, fmt.Errorf("reading the recorder's pod: %w", err)
	}
	exists := running != nil && belongs(running.ObjectMeta, r)
	if err := o.noteEnd(r, exists); err != nil {
		return false, err
	}
	if err := o.noteAddress(r, running); err != nil {
		return false, err
	}
	if exists {
		if running.DeletionTimestamp == nil {
			if err := o.removeRecorder(r, running); err != nil {
				return false, err
			}
		}
		message := fmt.Sprintf("The archive waits until the recorder's pod %s on the node %s has stopped", running.Name, running.Spec.NodeName)
		return false, o.update(r, nil, ended(r), archived(conditions.False, waiting{reasonRecorderStopping, message}))
	}
	o.readers.stop(r.Metadata.UID)
	held, err := o.claims.get(r.Metadata.Namespace, childName(r, claimSuffix))
	if err != nil {
		return false, fmt.Errorf("reading the ResourceClaim: %w", err)
	}
	if held != nil && belongs(held.ObjectMeta, r) && held.DeletionTimestamp == nil {
		if err := o.claims.remove(held.ObjectMeta, metav1.DeletePropagationBackground); err != nil {
			return false, fmt.Errorf("deleting the ResourceClaim: %w", err)
		}
	}
	return true, o.removeMIDIClaims(r)
}

// noteEnd writes the end of the session to the status, once. It comes
// before the operator deletes the pod. So a pod that is gone at this point
// ended without the operator, and it could have recorded.
func (o *operator) noteEnd(r *recording.Recording, exists bool) error {
	if r.Status.Snapshot == nil || r.Status.EndedAt != nil || r.Status.Archive.Markers != "" {
		return nil
	}
	now := time.Now().UTC().Truncate(time.Second)
	heard := o.readers.savedFrames(r.Metadata.UID)
	return o.update(r, func(s *recording.Status) {
		s.EndedAt, s.Frames = &now, heard
		if !exists && s.Recorder == recording.RecorderCreated {
			s.Recorder = recording.RecorderStarted
		}
	})
}

// mayHaveAudio reports whether the outbox can have files of the session.
func mayHaveAudio(r *recording.Recording) bool {
	return r.Status.Snapshot != nil && (r.Status.Recorder != "" || hasAudio(r))
}

// hasAudio reports whether the recorder ever told the operator about
// audio.
func hasAudio(r *recording.Recording) bool { return r.Status.StartedAt != nil || r.Status.Gaps != nil }

func nothingRecorded(r *recording.Recording) []conditions.Condition {
	return append(noChords(r), []conditions.Condition{
		ended(r),
		{Type: conditionContinuous, Status: conditions.Unknown, Reason: reasonNothingRecorded, Message: "Nothing was recorded"},
		archived(conditions.True, waiting{reasonNothingRecorded, "Nothing was recorded, so there are no files to archive"}),
	}...)
}

// archive moves the session to the archive, and writes its current
// markers to session.yaml.
func (o *operator) archive(r *recording.Recording, c *cluster) error {
	written := r.Status.Archive.Markers == markersHash(r.Spec.Markers)
	if r.Status.Archive.Markers != "" && r.Status.Archive.Directory == "" && !written {
		// A session without audio has no session.yaml, and its directory in
		// the outbox is gone. Another Job would find nothing and report
		// Missing.
		if err := o.update(r, func(s *recording.Status) { s.Archive.Markers = markersHash(r.Spec.Markers) }, nothingRecorded(r)...); err != nil {
			return err
		}
		written = true
	}
	// While Archived is False, a Job for other markers can be running or
	// can have run. So markers that are back at the last archived ones need
	// a Job too.
	now, _ := conditions.Find(r.Status.Conditions, conditionArchived)
	if written && now.Status == conditions.True {
		if done, err := o.archiveRest(r); err != nil || !done {
			return err
		}
		if err := o.clearRetry(r); err != nil {
			return err
		}
		if deleting(r) {
			if err := o.tellSongs(r, c); err != nil {
				return err
			}
			return o.removeFinalizer(r)
		}
		return nil
	}
	if r.Status.Archive.Directory == "" {
		directory, err := c.directory(r)
		if err != nil {
			return err
		}
		if err := o.update(r, func(s *recording.Status) { s.Archive.Directory = directory }, ended(r)); err != nil {
			return err
		}
	}
	if now.Status == conditions.True {
		message := fmt.Sprintf("The markers changed, and the archive in %s doesn't have the current ones yet", r.Status.Archive.Directory)
		if err := o.update(r, nil, archived(conditions.False, waiting{reasonMarkersChanged, message})); err != nil {
			return err
		}
	}
	if stopped, err := o.stopChords(r); err != nil || !stopped {
		return err
	}
	file := archiveSession(r)
	file.Song = o.songAtTheEnd(r)
	result, err := o.runJob(r, ofSession, commandArchive, file)
	if err != nil || result == nil {
		return err
	}
	if err := o.recordArchived(r, result.job, result.report); err != nil {
		return err
	}
	// The markers can have changed while the Job ran, and a deletion can
	// be waiting. Both are decided from the new status.
	return o.archive(r, c)
}

// recordArchived writes the result of a Job whose report is verified.
func (o *operator) recordArchived(r *recording.Recording, done *job, report *archiveReport) error {
	empty := report.StartedAt == nil
	change := func(s *recording.Status) {
		s.Archive.Markers, s.Archive.Job, s.Archive.Failure = done.Annotations[annotationMarkers], string(done.UID), nil
		if empty {
			// The program makes no directory for a session without audio.
			s.Archive.Directory = ""
			return
		}
		s.SampleRate, s.Frames = report.SampleRate, report.Frames
		s.StartedAt, s.Gaps, s.Length = earliest(s.StartedAt, report.StartedAt), &report.Gaps, length(report.Frames, report.SampleRate, time.Second)
	}
	if empty {
		return o.update(r, change, nothingRecorded(r)...)
	}
	where := fmt.Sprintf("%s and session.yaml are in %s in the claim %s", count(len(r.Status.Snapshot.Tracks), "track"), r.Status.Archive.Directory, r.Spec.Archive.ClaimName)
	if leavesOutTempo(r) {
		where += ". The recorder's image is older than the operator, so session.yaml has no tempo. status.tempo has it"
	}
	wanted := []conditions.Condition{ended(r)}
	wanted = append(wanted, notesAfter(r, report.Notes)...)
	wanted = append(wanted, archived(conditions.True, waiting{reasonFilesVerified, where}))
	return o.update(r, change, append(wanted, lasting(r, continuous(report.Gaps, report.GapFrames, report.SampleRate, upTo(r, report))))...)
}

// lateEnd is how much later than its last sample a session can end before
// the operator points it out. The recorder saves audio until it stops,
// which it does within seconds of the end.
const lateEnd = time.Minute

// upTo returns where the audio of an archived session ends. When no audio
// arrived for the last part of the session, it says how long that was.
func upTo(r *recording.Recording, report *archiveReport) string {
	last := *report.StartedAt
	if report.SampleRate > 0 {
		last = last.Add(duration(report.Frames, report.SampleRate))
	}
	text := "up to its last sample at " + last.UTC().Format(time.RFC3339)
	if r.Status.EndedAt != nil {
		if missing := r.Status.EndedAt.Sub(last); missing >= lateEnd {
			text += fmt.Sprintf(", which is %s before the session ended", missing.Round(time.Second))
		}
	}
	return text
}

// directory returns the session's path in the archive: the Studio, and
// the date and time of the first sample in the Recording's time zone.
// When another Recording of the namespace has that directory, the name of
// this one makes it different. The operator can't see the archive itself.
// If the directory has the files of a session that no longer has a
// Recording, the archive's Job refuses it with NameConflict.
//
// The operator doesn't know when the audio started if it never reached the
// recorder. The time of the snapshot is close to it, and session.yaml has
// the exact time.
func (c *cluster) directory(r *recording.Recording) (string, error) {
	in, err := zone(r.Spec.TimeZone)
	if err != nil {
		return "", fmt.Errorf("loading the time zone: %w", err)
	}
	started := r.Status.Snapshot.TakenAt
	if r.Status.StartedAt != nil {
		started = *r.Status.StartedAt
	}
	directory := r.Spec.Studio + "/" + started.In(in).Format("2006-01-02-1504")
	for index := range c.recordings {
		other := &c.recordings[index]
		if other.Metadata.Namespace == r.Metadata.Namespace && other.Metadata.UID != r.Metadata.UID && other.Status.Archive.Directory == directory {
			return directory + "-" + shorten(r.Metadata.Name, maxDirectoryName), nil
		}
	}
	return directory, nil
}

// maxDirectoryName is how much of a Recording's name goes into the name of
// a directory. A file's name can have 255 bytes, and a Recording's name
// alone can have 253.
const maxDirectoryName = 100

// namespaceGone lets go of a Recording whose namespace is being deleted.
// The API server refuses to create a Job there, and it deletes the outbox
// claim with the rest of the namespace. So the archive can't run, and the
// finalizer would only keep the namespace from going away.
func (o *operator) namespaceGone(r *recording.Recording, err error) error {
	if !errors.Is(err, apiclient.ErrNamespaceTerminating) {
		return err
	}
	if !deleting(r) {
		return nil
	}
	o.log("the namespace %s is being deleted, so the audio of the Recording %s that isn't archived is lost with its outbox claim", r.Metadata.Namespace, r.Metadata.Name)
	return o.removeFinalizer(r)
}
