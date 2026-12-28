package main

// When the screen goes black. A Ready screen lights a room where people do
// other things, so it goes black after the darkAfter of the Recorder. Any
// other picture has something that a person needs to see.
//
// With spec.live, somebody who plays an instrument lights the screen too.
// Other sound restarts the time of a lit screen, and leaves a dark one
// dark. With spec.tuner, a note that somebody holds for half a second also
// lights it. The state of the tuner itself, also a failed one, does neither.

import (
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// darkness follows how long the screen has shown nothing but Ready. It is
// only in memory, so a new pod starts with a lit screen and the full time.
type darkness struct {
	// since is when that began, and zero while there is something else.
	since time.Time
	// due wakes the loop at the moment when the screen has to go black. It
	// is nil when that isn't ahead.
	due <-chan time.Time
}

// lightUp starts the time again.
func (d *darkness) lightUp() { d.since = time.Time{} }

// covers reports whether the screen is black instead of showing p. waits
// means that the result of a press is still to come, or that a song plays.
func (d *darkness) covers(p picture, r *recording.Recorder, waits bool, does activity, now time.Time) bool {
	d.due = nil
	if r == nil || waits || !p.idle() {
		d.lightUp()
		return false
	}
	after, set := r.Spec.DarkTime()
	isLit := d.since.IsZero() || !set || now.Before(d.since.Add(after))
	if d.since.IsZero() || does.plays || does.sounds && isLit {
		d.since = now
	}
	if !set {
		return false
	}
	left := d.since.Add(after).Sub(now)
	if left <= 0 {
		return true
	}
	d.due = time.After(left)
	return false
}

// idle reports whether a picture says nothing but Ready. The last session is
// part of it once it is saved, or when it has no audio to save.
func (p picture) idle() bool {
	return p.State == stateReady && p.Message == "" && p.Unsaved == nil && (p.Last == nil || p.Last.State == lastSaved || p.Last.State == lastEmpty)
}
