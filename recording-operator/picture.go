package main

// What the screen shows. A picture is one line of GET /screen, and
// screen/testdata has an example of each state.
//
// The screen never guesses. What control can't find out is unknown, because
// a person who reads Ready talks freely.

import (
	"cmp"
	"fmt"
	"math"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	stateReady       = "ready"
	stateStarting    = "starting"
	stateRecording   = "recording"
	stateInterrupted = "interrupted"
	stateStopping    = "stopping"
	stateUnknown     = "unknown"

	lastSaving = "saving"
	lastSaved  = "saved"
	lastFailed = "failed"
)

type picture struct {
	State   string `json:"state"`
	Studio  string `json:"studio"`
	Message string `json:"message,omitempty"`
	// Dark asks for a black screen. The rest of the line is still the full
	// picture, so a screen that doesn't know the field shows Ready.
	Dark    bool             `json:"dark,omitempty"`
	Session *picturedSession `json:"session,omitempty"`
	Tracks  []picturedTrack  `json:"tracks,omitempty"`
	Last    *picturedLast    `json:"last,omitempty"`
}

type picturedSession struct {
	Name    string  `json:"name"`
	Seconds float64 `json:"seconds"`
	Gaps    int     `json:"gaps"`
}

// picturedTrack has no peak when nothing is being measured.
type picturedTrack struct {
	Name string   `json:"name"`
	Peak *float64 `json:"peak,omitempty"`
}

type picturedLast struct {
	State     string `json:"state"`
	Directory string `json:"directory,omitempty"`
	Message   string `json:"message,omitempty"`
}

const (
	// patience is how long a session can take to start or to stop before
	// the screen says what it waits for. Most take less.
	patience = 10 * time.Second

	// The recorder sends a state each second while it saves audio, and at
	// least every 10 seconds otherwise. An older state isn't news any more.
	capturingContact = 5 * time.Second
	idleContact      = 12 * time.Second

	// firstContact is how long a recorder that has just started can take to
	// answer.
	firstContact = 5 * time.Second

	// levelsContact is the age at which a level says nothing about now. The
	// recorder sends one every 50 ms.
	levelsContact = time.Second

	// limitWarning is how long before the end of a session by its
	// maxDuration the screen says so.
	limitWarning = 15 * time.Minute
)

const (
	messageNoAPIServer = "The API server doesn't answer"
	messageNoRecorder  = "The recorder doesn't answer, so it isn't known whether audio is being saved"
	messageNoStart     = "The space bar can't start a session. "
)

// sight is what the API server says about the studio.
type sight struct {
	recorder *recording.Recorder
	// tracks is what the next session would record. When there can't be
	// one, blocked says why. warning is why a session would have to wait.
	tracks           []string
	blocked, warning string

	// shown is the session that the screen is about, and nil when there is
	// none. It is active, or its recorder is still finishing.
	shown *recording.Recording
	last  *recording.Recording
}

// see finds what matters to one Recorder.
func see(namespace, name string, held objects) sight {
	var s sight
	for index := range held.recorders {
		if held.recorders[index].Metadata.Name == name {
			s.recorder = &held.recorders[index]
		}
	}
	if s.recorder == nil {
		return s
	}
	s.shown, s.last = sessionsOf(s.recorder.Spec.Studio, held.recordings)

	c := &cluster{studios: map[string]studio.Studio{}, studioKindMissing: held.studioKindMissing}
	for _, each := range held.studios {
		c.studios[namespace+"/"+each.Metadata.Name] = each
	}
	if _, err := zone(s.recorder.Spec.TimeZone); err != nil {
		s.blocked = fmt.Sprintf("spec.timeZone of the Recorder %s is %q, which isn't an IANA time zone", name, s.recorder.Spec.TimeZone)
		return s
	}
	from, tracks, why := c.selectTracks(namespace, s.recorder.Spec.Studio, s.recorder.Spec.Channels)
	if why != nil {
		s.blocked = why.message
		return s
	}
	for _, track := range tracks {
		s.tracks = append(s.tracks, track.Name)
	}
	if _, err := from.ReadySource(tracks[0].Source); err != nil {
		s.warning = sentence(err.Error())
	}
	return s
}

// sessionsOf returns the session that the screen of a Studio is about, and
// the newest one before it that has audio. Several can be active, and the
// first is the one that has audio, because the others wait for it.
func sessionsOf(studioName string, recordings []recording.Recording) (shown, last *recording.Recording) {
	for index := range recordings {
		each := &recordings[index]
		switch {
		case each.Spec.Studio != studioName:
		case each.Active() || finishing(each):
			if shown == nil || precedence(each, shown) < 0 {
				shown = each
			}
		case each.Status.Snapshot != nil && !recordedNothing(each):
			if last == nil || each.Status.Snapshot.TakenAt.After(last.Status.Snapshot.TakenAt) {
				last = each
			}
		}
	}
	return shown, last
}

func precedence(a, b *recording.Recording) int {
	rank := func(r *recording.Recording) (int, int64) {
		rank, taken := 0, int64(math.MaxInt64)
		if !r.Active() {
			rank += 4
		}
		if r.Status.StartedAt == nil {
			rank += 2
		}
		if held := r.Status.Snapshot; held != nil {
			taken = held.TakenAt.UnixNano()
		}
		return rank, taken
	}
	rankA, takenA := rank(a)
	rankB, takenB := rank(b)
	return cmp.Or(cmp.Compare(rankA, rankB), cmp.Compare(takenA, takenB), cmp.Compare(a.Metadata.Name, b.Metadata.Name))
}

// finishing reports whether a session that ended can still have a recorder.
func finishing(r *recording.Recording) bool {
	return r.Status.RecorderAddress != "" || r.Status.EndedAt == nil && r.Status.Snapshot != nil && r.Status.Archive.Markers == ""
}

func recordedNothing(r *recording.Recording) bool {
	held, _ := conditions.Find(r.Status.Conditions, conditionArchived)
	return held.Reason == reasonNothingRecorded
}

// active returns the session that a press would end.
func (s sight) active() *recording.Recording {
	if s.shown == nil || !s.shown.Active() {
		return nil
	}
	return s.shown
}

// hearing is what the recorder of the shown session said, and when.
type hearing struct {
	// since is when control started to listen to this recorder.
	since    time.Time
	state    *recorderState
	stateAt  time.Time
	peaks    []float64
	peaksAt  time.Time
	warnings outboxWarnings
}

// current returns the recorder's state, or nil when the last one is too
// old to say anything about now.
func (h hearing) current(now time.Time) *recorderState {
	limit := idleContact
	if h.state != nil && h.state.Capturing {
		limit = capturingContact
	}
	if h.state == nil || now.Sub(h.stateAt) > limit {
		return nil
	}
	return h.state
}

// moment is everything else that a picture depends on.
type moment struct {
	now time.Time
	// reachable is whether the watches have the present state of the API
	// server.
	reachable bool
	// since is when the shown session first had its present activity.
	since time.Time
	// seconds and gaps are the last known length and gaps of the shown
	// session. They stay when its recorder is gone.
	seconds float64
	gaps    int
	// complaint is about a key press, and keyboardLost is true while
	// nobody can press anything.
	complaint    string
	keyboardLost bool
}

func draw(s sight, h hearing, m moment) picture {
	var p picture
	if s.recorder != nil {
		p.Studio = s.recorder.Spec.Studio
	}
	if s.last != nil {
		p.Last = lastOf(s.last)
	}
	if s.shown != nil {
		p.Session = &picturedSession{Name: s.shown.Metadata.Name, Seconds: m.seconds, Gaps: m.gaps}
		p.State, p.Message = sessionState(s.shown, h, m)
		p.Tracks = tracksOf(s.shown, h, p.State, m.now)
	} else {
		p.State, p.Message = idleState(s, m)
		if p.State == stateReady {
			for _, name := range s.tracks {
				p.Tracks = append(p.Tracks, picturedTrack{Name: name})
			}
		}
	}
	switch {
	case m.complaint != "":
		p.Message = m.complaint
	case p.Message == "" && m.keyboardLost:
		p.Message = "No keyboard with a space bar answers, so the key has no effect"
	}
	return p
}

func idleState(s sight, m moment) (state, message string) {
	switch {
	case !m.reachable:
		return stateUnknown, messageNoAPIServer
	case s.recorder == nil:
		return stateUnknown, "The Recorder of this screen doesn't exist any more"
	case s.blocked != "":
		return stateReady, messageNoStart + s.blocked
	}
	return stateReady, s.warning
}

// sessionState trusts the recorder more than the API server about whether
// audio is being saved, because the recorder is the one that saves it.
func sessionState(r *recording.Recording, h hearing, m moment) (state, message string) {
	heard := h.current(m.now)
	saves := heard != nil && heard.Capturing
	reported, _ := conditions.Find(r.Status.Conditions, conditionCapturing)
	switch {
	case !m.reachable && saves && r.Active():
		return stateRecording, messageNoAPIServer + ", so the space bar can't end the session"
	case !m.reachable:
		return stateUnknown, messageNoAPIServer
	case !r.Active():
		if m.now.Sub(m.since) < patience {
			return stateStopping, ""
		}
		if r.Status.EndedAt == nil {
			return stateStopping, "The operator hasn't stopped the recorder yet"
		}
		archive, _ := conditions.Find(r.Status.Conditions, conditionArchived)
		return stateStopping, archive.Message
	case saves:
		return stateRecording, warningOf(r, h, m.now)
	case r.Status.RecorderAddress != "" && heard == nil:
		if r.Status.StartedAt == nil && h.state == nil && m.now.Sub(h.since) < firstContact {
			return stateStarting, ""
		}
		return stateUnknown, messageNoRecorder
	case heard != nil && (heard.hasAudio() || r.Status.StartedAt != nil):
		return stateInterrupted, heard.Message
	case heard != nil:
		return stateStarting, m.patient(heard.Reason, heard.Message)
	case r.Status.StartedAt != nil:
		return stateInterrupted, reported.Message
	}
	if reported.Reason == "" && m.now.Sub(m.since) >= patience {
		return stateStarting, "The operator hasn't picked up the session yet"
	}
	return stateStarting, m.patient(reported.Reason, reported.Message)
}

// patient returns the message of a reason that is part of every session
// only when it takes long.
func (m moment) patient(reason, message string) string {
	if (ordinary[reason] && reason != reasonSourceHeldByRecording || unannounced[reason]) && m.now.Sub(m.since) < patience {
		return ""
	}
	return message
}

// warningOf returns the first thing that can spoil a session that is being
// saved, or an empty string.
func warningOf(r *recording.Recording, h hearing, now time.Time) string {
	reported, _ := conditions.Find(r.Status.Conditions, conditionCapturing)
	due, limited := deadline(r)
	switch {
	case reported.Reason == reasonSourceMuted || reported.Reason == reasonSourceVolumeNotUnity:
		return reported.Message
	case h.warnings.slow != "":
		return h.warnings.slow
	case h.warnings.low != "":
		return "The outbox has space for less than an hour of audio"
	case limited && due.Sub(now) < limitWarning:
		where, err := zone(r.Spec.TimeZone)
		if err != nil {
			where = time.UTC
		}
		return fmt.Sprintf("The session ends at %s, when it reaches its limit of %s", due.In(where).Format("15:04"), r.Spec.MaxDuration)
	}
	return ""
}

func tracksOf(r *recording.Recording, h hearing, state string, now time.Time) []picturedTrack {
	if r.Status.Snapshot == nil {
		return nil
	}
	var tracks []picturedTrack
	for _, track := range r.Status.Snapshot.Tracks {
		tracks = append(tracks, picturedTrack{Name: track.Name})
	}
	if state == stateRecording && len(h.peaks) == len(tracks) && now.Sub(h.peaksAt) <= levelsContact {
		for index := range tracks {
			tracks[index].Peak = &h.peaks[index]
		}
	}
	return tracks
}

// lastOf says what became of a session that ended.
func lastOf(r *recording.Recording) *picturedLast {
	last := &picturedLast{State: lastSaving, Directory: r.Status.Archive.Directory}
	held, _ := conditions.Find(r.Status.Conditions, conditionArchived)
	failure := r.Status.Archive.Failure
	switch {
	case held.Status == conditions.True:
		last.State = lastSaved
	case failure != nil && failure.RetryAt == nil:
		last.State, last.Message = lastFailed, failure.Message
	}
	return last
}

// lengthOf returns the seconds of audio in a state, rounded to what the
// screen shows.
func lengthOf(s recorderState) float64 {
	if s.SampleRate <= 0 {
		return 0
	}
	return math.Round(float64(s.Frames)/float64(s.SampleRate)*10) / 10
}
