package main

// The end of the song that a session played along to. Its Jobs start only
// after the archive has the session, and they never change what the operator
// says about the session. A deleted Recording waits for them too, because the
// outbox still has the song.

import (
	"fmt"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// songSettled reports whether the outbox has nothing of a song.
func songSettled(r *recording.Recording) bool {
	return !hasSong(r) || r.Status.PlayAlong.Archive.Markers != ""
}

// archiveSong moves the song to the archive, in a directory of the session's.
// It returns true when there is nothing left to move.
func (o *operator) archiveSong(r *recording.Recording) (bool, error) {
	if songSettled(r) {
		return true, nil
	}
	running, err := o.songPod(r)
	if err != nil {
		return false, err
	}
	if running != nil {
		return false, o.update(r, nil, ofSong.failed(waiting{reasonRecorderStopping,
			fmt.Sprintf("The archive has the session, and the song waits until the pod %s on the node %s has stopped", running.Name, running.Spec.NodeName)}))
	}
	if r.Status.PlayAlong.Recorder == "" || r.Status.Archive.Directory == "" {
		return true, o.noSong(r)
	}
	if r.Status.PlayAlong.Archive.Directory == "" {
		if err := o.update(r, func(s *recording.Status) { s.PlayAlong.Archive.Directory = s.Archive.Directory + "/" + songSuffix }); err != nil {
			return false, err
		}
	}
	result, err := o.runJob(r, ofSong, commandArchive, songArchiveSession(r))
	if err != nil || result == nil {
		return false, err
	}
	return true, o.recordSong(r, result.job, result.report)
}

// noSong reports that a session has no song. A condition that is False already
// says why.
func (o *operator) noSong(r *recording.Recording) error {
	if held, _ := conditions.Find(r.Status.Conditions, conditionPlayAlongCaptured); held.Status == conditions.False && held.Reason != reasonRecorderStopping {
		return nil
	}
	return o.update(r, nil, ofSong.failed(waiting{reasonNothingRecorded, "Nothing of the song was recorded. The session's tracks aren't affected"}))
}

// recordSong writes the result of a Job whose report is verified.
func (o *operator) recordSong(r *recording.Recording, done *job, report *archiveReport) error {
	empty := report.StartedAt == nil
	change := func(s *recording.Status) {
		progress := &s.PlayAlong.Archive
		progress.Markers, progress.Job, progress.Failure = done.Annotations[annotationMarkers], string(done.UID), nil
		if empty {
			progress.Directory = ""
			return
		}
		s.PlayAlong.StartedAt = earliest(s.PlayAlong.StartedAt, report.StartedAt)
	}
	if empty {
		return o.update(r, change, ofSong.failed(waiting{reasonNothingRecorded, "Nothing of the song was recorded. The session's tracks aren't affected"}))
	}
	message := fmt.Sprintf("%s of the song and session.yaml are in %s in the claim %s",
		count(len(songTracks(r.Status.Snapshot.PlayAlong)), "track"), r.Status.PlayAlong.Archive.Directory, r.Spec.Archive.ClaimName)
	if report.Gaps > 0 {
		message += fmt.Sprintf(". They have %s of silence in %s, and the first one is from before the song's recorder started",
			length(report.GapFrames, report.SampleRate, time.Millisecond), count(report.Gaps, "gap"))
	}
	return o.update(r, change, conditions.Condition{Type: conditionPlayAlongCaptured, Status: conditions.True, Reason: reasonFilesVerified, Message: message})
}

// discardSong deletes the song of a Recording that a person deleted and
// doesn't want archived, after the session's own audio, and then lets the
// Recording go.
func (o *operator) discardSong(r *recording.Recording) error {
	if songSettled(r) || r.Status.PlayAlong.Recorder == "" {
		return o.removeFinalizer(r)
	}
	running, err := o.songPod(r)
	if err != nil || running != nil {
		// The watch reports when the pod is gone.
		return err
	}
	archive, err := o.jobs.get(r.Metadata.Namespace, ofSong.job(r, commandArchive))
	if err != nil {
		return fmt.Errorf("reading the song's archive Job: %w", err)
	}
	if archive != nil && belongs(archive.ObjectMeta, r) {
		return o.removeJob(archive)
	}
	missing, err := o.outboxMissing(r)
	if err != nil {
		return err
	}
	if missing {
		return o.removeFinalizer(r)
	}
	result, err := o.runJob(r, ofSong, commandDiscard, songSession(r))
	if err != nil || result == nil {
		return err
	}
	return o.removeFinalizer(r)
}
