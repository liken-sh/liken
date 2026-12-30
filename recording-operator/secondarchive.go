package main

// The end of what a second recorder saved. Its Jobs start only after the archive has
// the session, and they never change what the operator says about the session. A
// deleted Recording waits for them too, because the outbox still has the files.

import (
	"errors"
	"fmt"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// secondSettled reports whether the outbox has nothing of a second recorder.
func secondSettled(s secondRecorder, r *recording.Recording) bool {
	return !s.saves(r) || s.run(&r.Status).Archive.Markers != ""
}

// archiveSeconds moves what each one saved to a directory of its own in the
// session's. It returns true when there is nothing left to move. One that fails
// doesn't hold up the other.
func (o *operator) archiveSeconds(r *recording.Recording) (bool, error) {
	done, problems := true, []error{}
	for _, s := range secondRecorders {
		settled, err := o.archiveSecond(s, r)
		done, problems = done && settled, append(problems, err)
	}
	return done, errors.Join(problems...)
}

func (o *operator) archiveSecond(s secondRecorder, r *recording.Recording) (bool, error) {
	if secondSettled(s, r) {
		return true, nil
	}
	running, err := o.secondPod(s, r)
	if err != nil {
		return false, err
	}
	if running != nil {
		return false, o.update(r, nil, s.set().failed(waiting{reasonRecorderStopping,
			fmt.Sprintf("The archive has the session, and %s must wait until the pod %s on the node %s has stopped", s.words().what, running.Name, running.Spec.NodeName)}))
	}
	if s.run(&r.Status).Recorder == "" || r.Status.Archive.Directory == "" {
		return true, o.nothingOfSecond(s, r)
	}
	if s.run(&r.Status).Archive.Directory == "" {
		if err := o.update(r, func(status *recording.Status) {
			s.run(status).Archive.Directory = status.Archive.Directory + "/" + s.words().suffix
		}); err != nil {
			return false, err
		}
	}
	result, err := o.runJob(r, s.set(), commandArchive, s.archiveSession(r))
	if err != nil || result == nil {
		return false, err
	}
	return true, o.recordSecond(s, r, result.job, result.report)
}

func nothingSaved(s secondRecorder) conditions.Condition {
	return s.set().failed(waiting{reasonNothingRecorded, fmt.Sprintf("Nothing of %s was recorded. %s", s.words().what, tracksUnharmed)})
}

// nothingOfSecond reports that a session has no files of a second recorder. A
// condition that is False already says why.
func (o *operator) nothingOfSecond(s secondRecorder, r *recording.Recording) error {
	if held, _ := conditions.Find(r.Status.Conditions, s.set().condition); held.Status == conditions.False && held.Reason != reasonRecorderStopping {
		return nil
	}
	return o.update(r, nil, nothingSaved(s))
}

// nothingOfSeconds does that for a session that recorded nothing.
func (o *operator) nothingOfSeconds(r *recording.Recording) error {
	var problems []error
	for _, s := range secondRecorders {
		if s.saves(r) {
			problems = append(problems, o.nothingOfSecond(s, r))
		}
	}
	return errors.Join(problems...)
}

// recordSecond writes the result of a Job whose report is verified.
func (o *operator) recordSecond(s secondRecorder, r *recording.Recording, done *job, report *archiveReport) error {
	empty := report.StartedAt == nil
	change := func(status *recording.Status) {
		run := s.run(status)
		run.Archive.Markers, run.Archive.Job, run.Archive.Failure = done.Annotations[annotationMarkers], string(done.UID), nil
		if empty {
			run.Archive.Directory = ""
			return
		}
		run.StartedAt = earliest(run.StartedAt, report.StartedAt)
	}
	if empty {
		return o.update(r, change, nothingSaved(s))
	}
	return o.update(r, change, s.archived(r, report))
}

// discardSeconds deletes what the second recorders of a Recording saved that a
// person deleted and doesn't want archived, after the session's own audio, and then
// lets the Recording go.
func (o *operator) discardSeconds(r *recording.Recording) error {
	done, problems := true, []error{}
	for _, s := range secondRecorders {
		gone, err := o.discardSecond(s, r)
		done, problems = done && gone, append(problems, err)
	}
	if err := errors.Join(problems...); err != nil || !done {
		return err
	}
	return o.removeFinalizer(r)
}

// discardSecond returns true when the outbox has nothing of a second recorder.
func (o *operator) discardSecond(s secondRecorder, r *recording.Recording) (bool, error) {
	if secondSettled(s, r) || s.run(&r.Status).Recorder == "" {
		return true, nil
	}
	running, err := o.secondPod(s, r)
	if err != nil || running != nil {
		// The watch reports when the pod is gone.
		return false, err
	}
	archive, err := o.jobs.get(r.Metadata.Namespace, s.set().job(r, commandArchive))
	if err != nil {
		return false, fmt.Errorf("reading the archive Job of %s: %w", s.words().what, err)
	}
	if archive != nil && belongs(archive.ObjectMeta, r) {
		return false, o.removeJob(archive)
	}
	missing, err := o.outboxMissing(r)
	if err != nil || missing {
		return missing, err
	}
	result, err := o.runJob(r, s.set(), commandDiscard, s.session(r))
	return result != nil, err
}
