package main

// Audio that the recorder had saved and no longer finds. After a power
// loss, the outbox's disk can be missing while the directory that it was
// mounted on exists. The next recorder then finds an empty outbox and
// starts the session again on another disk. Neither it nor the archive's
// program can tell that from a new session. Only the operator knows that
// there was audio before.

import (
	"fmt"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// crashLoss is the most audio that a crash of the recorder or of its
// machine can explain. The recorder syncs its files every 2 seconds, and
// never leaves more than about 3 seconds of audio for one sync. The rest
// allows for a sync that takes long.
//
// The start of the session doesn't move at all in a crash, because the
// recorder syncs it to the gap log before it reports it. A little tolerance
// there costs nothing, because no more audio than that can be missing.
const crashLoss = 10 * time.Second

// savedAudio is how far the audio of a session got.
type savedAudio struct {
	started time.Time
	frames  int64
}

// after returns the audio that a state has, and how much is missing from
// it that an earlier state had.
func (s savedAudio) after(next recorderState) (savedAudio, time.Duration) {
	switch {
	case next.StartedAt == nil || next.SampleRate <= 0:
		// A new recorder reports no audio until it has read the outbox.
		return s, 0
	case !s.started.Equal(*next.StartedAt):
		// lostStart compares the starts, with the one in the status.
		return savedAudio{*next.StartedAt, next.Frames}, 0
	case next.Frames >= s.frames:
		return savedAudio{s.started, next.Frames}, 0
	}
	missing := duration(s.frames-next.Frames, next.SampleRate)
	if missing <= crashLoss {
		return s, 0
	}
	return savedAudio{s.started, next.Frames}, missing
}

// lostStart returns how much later than the session's first sample other
// audio starts, and 0 when the two are the same.
func lostStart(r *recording.Recording, started *time.Time) time.Duration {
	if r.Status.StartedAt == nil || started == nil {
		return 0
	}
	if missing := started.Sub(*r.Status.StartedAt); missing > crashLoss {
		return missing
	}
	return 0
}

// earliest keeps the start of the session. A later one is from a recorder
// that lost the first part.
func earliest(held, started *time.Time) *time.Time {
	if held == nil || started != nil && started.Before(*held) {
		return started
	}
	return held
}

func earlierAudioMissing(r *recording.Recording, missing time.Duration) conditions.Condition {
	return conditions.Condition{Type: conditionContinuous, Status: conditions.False, Reason: reasonEarlierAudioMissing, Message: fmt.Sprintf(
		"%s of the session is missing from the outbox claim %s, although the recorder had saved audio of that time. It can still be on the outbox's disk, if that disk isn't mounted. The recorder goes on with what comes now",
		missing.Round(time.Second), r.Spec.Outbox.ClaimName)}
}

// lasting returns the Continuous condition to write. After audio went
// missing, the recorder's later states and the archive's report don't
// mention it, so the condition keeps saying it.
func lasting(r *recording.Recording, next conditions.Condition) conditions.Condition {
	if held, _ := conditions.Find(r.Status.Conditions, conditionContinuous); held.Reason == reasonEarlierAudioMissing {
		return held
	}
	return next
}

// startMissing is the failure of an archive that has everything that its
// Job found, and not the first part of the session. A person decides about
// it, because the missing part can be on a disk that they can mount.
func startMissing(r *recording.Recording, missing time.Duration) *waiting {
	return &waiting{reasonEarlierAudioMissing, fmt.Sprintf(
		"The archive in %s has no audio of the first %s of the session. That part can still be on the disk of the outbox claim %s, if the disk wasn't mounted later",
		r.Status.Archive.Directory, missing.Round(time.Second), r.Spec.Outbox.ClaimName)}
}
