package main

// The recorder of the song that a session plays along to. It shares the splitter's
// ResourceClaim. secondrecorder.go has what it does like every second recorder.

import (
	"fmt"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// recorderOutboxReserved is the recorder's reason for a disk that has only the space
// left that is for the session.
const recorderOutboxReserved = "OutboxReserved"

// hasBacking reports whether a session has a song to save.
func hasBacking(r *recording.Recording) bool {
	return r.Status.Snapshot != nil && r.Status.Snapshot.PlayAlong != nil
}

type backingTrack struct{}

func (backingTrack) words() secondWords {
	return secondWords{suffix: backingSuffix, what: "the song", pending: reasonSongPending, saving: reasonSavingSong, sinkGone: reasonSplitterNotReady}
}

func (backingTrack) set() fileSet { return ofBacking }

func (backingTrack) saves(r *recording.Recording) bool { return hasBacking(r) }

func (backingTrack) run(s *recording.Status) *recording.SecondRecorder {
	return &s.PlayAlong.SecondRecorder
}

func (backingTrack) look(o *operator, r *recording.Recording, c *cluster) error {
	if !hasBacking(r) {
		return nil
	}
	return o.noteWithout(r, c)
}

func (backingTrack) sinkClaim(r *recording.Recording) (string, string) {
	return r.Status.Snapshot.PlayAlong.ResourceClaimName, "the splitter of the Recorder " + r.Spec.PlayAlong.Recorder
}

func (backingTrack) ready(*operator, *recording.Recording) (*waiting, error) { return nil, nil }

func (backingTrack) complete(*recording.Recording, *pod) {}

func (backingTrack) session(r *recording.Recording) sessionFile { return backingSession(r) }

func (backingTrack) archiveSession(r *recording.Recording) sessionFile {
	return backingArchiveSession(r)
}

func (backingTrack) tracks(r *recording.Recording) int {
	return len(backingTracks(r.Status.Snapshot.PlayAlong))
}

func (backingTrack) signalLost(r *recording.Recording) string {
	return fmt.Sprintf("The splitter of the Recorder %s sends it", r.Spec.PlayAlong.Recorder)
}

func (b backingTrack) judge(r *recording.Recording, running *pod, _ *recorderState) conditions.Condition {
	return conditions.Condition{Type: conditionPlayAlongCaptured, Status: conditions.True, Reason: reasonSavingSong,
		Message: fmt.Sprintf("The recorder in the pod %s saves the song in %s", running.Name, count(b.tracks(r), "track"))}
}

func (b backingTrack) archived(r *recording.Recording, report *archiveReport) conditions.Condition {
	message := fmt.Sprintf("%s of the song and session.yaml are in %s in the claim %s",
		count(b.tracks(r), "track"), r.Status.PlayAlong.Archive.Directory, r.Spec.Archive.ClaimName)
	// The first gap is the time before this recorder's own start, which every session
	// has. Only the ones after it are a loss.
	silence := length(report.GapFrames, report.SampleRate, time.Millisecond)
	switch {
	case report.Gaps == 1:
		message += fmt.Sprintf(". The song's recorder started %s after the session, so the files begin with silence", silence)
	case report.Gaps > 1:
		message += fmt.Sprintf(". They have %s of silence in %s, and the first one is from before the song's recorder started", silence, count(report.Gaps, "gap"))
	}
	return conditions.Condition{Type: conditionPlayAlongCaptured, Status: conditions.True, Reason: reasonFilesVerified, Message: message}
}
