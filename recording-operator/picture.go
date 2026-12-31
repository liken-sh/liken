package main

// What the screen shows. A picture is one line of GET /screen, and
// screen/testdata has an example of each state.
//
// The screen never guesses. What control can't find out is unknown, because
// a person who reads Ready talks freely.

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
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
	lastEmpty  = "empty"
)

type picture struct {
	// Now is the time of the line in milliseconds since control started.
	// Every other time in the line is on the same clock.
	Now     float64 `json:"now"`
	State   string  `json:"state"`
	Studio  string  `json:"studio"`
	Message string  `json:"message,omitempty"`
	// Muted means that the session saves only silence, and NoKeyboard that
	// nobody can press the space bar. The message can be about something
	// else at the same time.
	Muted      bool `json:"muted,omitempty"`
	NoKeyboard bool `json:"no_keyboard,omitempty"`
	// NoPads means that a hit of a pad does nothing. The message stays for
	// everything else, because the keys go on working.
	NoPads bool `json:"no_pads,omitempty"`
	// Dark asks for a black screen. The rest of the line is still the full
	// picture, so a screen that doesn't know the field shows Ready.
	Dark    bool             `json:"dark,omitempty"`
	Session *picturedSession `json:"session,omitempty"`
	// Live means that the Recorder asks for levels or notes between
	// sessions.
	Live        bool                 `json:"live,omitempty"`
	Tracks      []picturedTrack      `json:"tracks,omitempty"`
	Instruments []picturedInstrument `json:"instruments,omitempty"`
	// Sequencers has the notes of each Sequencer whose port has a listener.
	Sequencers []picturedSequencer `json:"sequencers,omitempty"`
	// Last is the newest session that is over.
	Last *picturedLast `json:"last,omitempty"`
	// Unsaved is an older session that isn't archived because of a fault.
	Unsaved *picturedLast `json:"unsaved,omitempty"`
	// Tuner comes with every state but unknown.
	Tuner *picturedTuner `json:"tuner,omitempty"`
	// PlayAlong comes with every state but unknown.
	PlayAlong *picturedBacking `json:"playAlong,omitempty"`
	// Page is the page that is open. A screen without it shows the rest of the
	// line, which is why a page never replaces another field.
	Page *picturedPage `json:"page,omitempty"`
}

type picturedSession struct {
	Name    string  `json:"name"`
	Seconds float64 `json:"seconds"`
	Gaps    int     `json:"gaps"`
	Markers int     `json:"markers,omitempty"`
	// FreeSeconds is how long the outbox has room at the rate of the
	// session, in whole minutes.
	FreeSeconds *int64 `json:"free_seconds,omitempty"`
}

// picturedTrack has no peak when nothing is being measured.
type picturedTrack struct {
	Name   string `json:"name"`
	Number int    `json:"number,omitempty"`
	// Peak is the highest level since the line before, in dBFS, and RMS is
	// the mean of the power since then.
	Peak *float64 `json:"peak,omitempty"`
	RMS  *float64 `json:"rms,omitempty"`
	// Pitch is what the tuner hears, while the channel has a single one.
	Pitch *picturedPitch `json:"pitch,omitempty"`
	// Chord is there in place of the pitch while somebody plays a chord on an input of the
	// chord finder (chordbeside.go).
	Chord *picturedBeside `json:"chord,omitempty"`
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
	messageNoAPIServer = "Can't reach the cluster"
	messageNoRecorder  = "The recorder isn't responding. Your audio may not be saving"
	messageNoStart     = "Can't record. "
)

// sight is what the API server says about the studio.
type sight struct {
	recorder *recording.Recorder
	// tracks is what the next session would record. When none can start
	// now, there are no tracks, and blocked says why.
	tracks  []recording.Track
	blocked string

	// shown is the session that the screen is about, and nil when there is
	// none. It is active, or its recorder is still finishing.
	shown *recording.Recording
	// last is the newest session that is over.
	last *recording.Recording
	// unsaved is the session that needs a person most, of the ones that are
	// older than last and aren't archived because of a fault.
	unsaved *recording.Recording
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
	s.shown, s.last, s.unsaved = sessionsOf(s.recorder.Spec.Studio, held.recordings)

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
	if _, err := from.ReadySource(tracks[0].Source); err != nil {
		s.blocked = notReady(from, err)
		return s
	}
	for _, track := range tracks {
		s.tracks = append(s.tracks, recording.Track{Number: track.Number, Name: track.Name})
	}
	return s
}

// interfaceAway has the reasons of a Studio that studio-operator gives when
// no audio interface answers to its selector. Usually the mixer is off or
// unplugged then.
var interfaceAway = map[string]bool{"NoMatch": true, "SourceNotFound": true, "SourceNotReady": true}

// notReady returns why a Studio's Source can't be used now. The person who
// reads it holds an instrument, so the usual cause has words of its own in
// place of the names of objects.
//
// A Studio with several interfaces is ready only when all of them are there.
// The message of its condition starts with the name of the entry that is
// away, and without that name a person could look at the wrong mixer.
func notReady(from studio.Studio, err error) string {
	var fault *studio.NotReadyError
	switch {
	case !errors.As(err, &fault) || !interfaceAway[fault.Reason]:
		return sentence(err.Error())
	case len(from.Spec.Sources) > 1:
		return fmt.Sprintf("Not every audio interface of %s is available. %s", from.Metadata.Name, fault.Message)
	}
	return fmt.Sprintf("The audio interface of %s isn't available. Turn the mixer on and check its USB cable", from.Metadata.Name)
}

// sessionsOf returns the session that the screen of a Studio is about, and
// the two that are over which the Ready screen reports on. Several can be
// active, and the first is the one that has audio, because the others wait
// for it.
//
// The person who just played wants to know what became of that take, so last
// is always the newest. The audio of an older one that isn't archived is only
// in the outbox, so unsaved has it too.
func sessionsOf(studioName string, recordings []recording.Recording) (shown, last, unsaved *recording.Recording) {
	var troubled []*recording.Recording
	for index := range recordings {
		each := &recordings[index]
		if each.Spec.Studio != studioName {
			continue
		}
		if each.Active() || finishing(each) {
			if shown == nil || precedence(each, shown) < 0 {
				shown = each
			}
			continue
		}
		if last == nil || newest(each, last) < 0 {
			last = each
		}
		if troubleOf(each).kind != noTrouble {
			troubled = append(troubled, each)
		}
	}
	slices.SortFunc(troubled, concern)
	for _, each := range troubled {
		if each != last {
			return shown, last, each
		}
	}
	return shown, last, nil
}

// newest orders the sessions that are over by their end, the latest first.
func newest(a, b *recording.Recording) int {
	return cmp.Or(over(b).Compare(over(a)), cmp.Compare(a.Metadata.Name, b.Metadata.Name))
}

// concern orders the sessions that aren't archived. One that waits for a
// person comes before one that is tried again, because nothing else will
// save it.
func concern(a, b *recording.Recording) int {
	return cmp.Or(cmp.Compare(troubleOf(b).kind, troubleOf(a).kind), newest(a, b))
}

// over returns when a session ended. One that never got its interface has
// no such time in its status, and then the operator's last word about its
// archive is the closest.
func over(r *recording.Recording) time.Time {
	switch {
	case r.Status.EndedAt != nil:
		return *r.Status.EndedAt
	case r.Status.Snapshot != nil:
		return r.Status.Snapshot.TakenAt
	}
	held, _ := conditions.Find(r.Status.Conditions, conditionArchived)
	return held.LastTransitionTime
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

// recordedNothing reports whether a session that is over has no audio. One
// without a snapshot never had a recorder.
func recordedNothing(r *recording.Recording) bool {
	held, _ := conditions.Find(r.Status.Conditions, conditionArchived)
	return r.Status.Snapshot == nil || held.Reason == reasonNothingRecorded
}

// inArchive reports whether all audio of a session is in the archive. The
// operator writes the hash of the markers only after a Job that verified
// every track. When somebody changes the markers later, Archived is False
// until another Job has written them to session.yaml, or for as long as that
// fails. The audio is safe all that time.
func inArchive(r *recording.Recording) bool {
	held, _ := conditions.Find(r.Status.Conditions, conditionArchived)
	return held.Status == conditions.True || r.Status.Archive.Markers != ""
}

// trouble is what keeps a session that is over out of the archive.
type trouble struct {
	kind    troubleKind
	message string
	// retryAt is when the operator tries again, or nil when nobody knows.
	retryAt *time.Time
}

// troubleKind says who can end the trouble. A higher one matters more.
type troubleKind int

const (
	noTrouble troubleKind = iota
	// repeats means that the operator or Kubernetes tries again.
	repeats
	needsPerson
)

// troubleOf returns why a session isn't archived. A Job that failed has a
// failure in the status, and one that can't start has only the condition.
func troubleOf(r *recording.Recording) trouble {
	held, _ := conditions.Find(r.Status.Conditions, conditionArchived)
	last := r.Status.Archive.Failure
	switch {
	case inArchive(r) || recordedNothing(r):
		return trouble{}
	case last != nil && last.Command != commandArchive:
		// A person asked to discard this audio, so nobody misses it.
		return trouble{}
	case last != nil && last.RetryAt == nil:
		return trouble{kind: needsPerson, message: last.Message}
	case held.Reason == reasonOutboxMissing:
		return trouble{kind: needsPerson, message: held.Message}
	case last != nil:
		return trouble{kind: repeats, message: last.Message, retryAt: last.RetryAt}
	case held.Reason != "" && !ordinary[held.Reason] && !unannounced[held.Reason]:
		return trouble{kind: repeats, message: held.Message}
	}
	return trouble{}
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
	since   time.Time
	state   *recorderState
	stateAt time.Time
	// lost is true from the end of a connection that had a state until the
	// next state.
	lost bool
	// peaks and rms have the levels of the tracks since the last line.
	peaks    []float64
	rms      []float64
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
	// complaint is about a key press, keyboardLost is true while nobody can
	// press anything, and padsLost while no pad does what its key does.
	complaint    string
	keyboardLost bool
	padsLost     bool
	// cantStart is true when the complaint says that no session can start.
	// The watch doesn't show that yet.
	cantStart bool
}

func draw(s sight, h hearing, m moment) picture {
	var p picture
	if s.recorder != nil {
		p.Studio = s.recorder.Spec.Studio
	}
	p.Last, p.Unsaved = lastOf(s.last, m.now), lastOf(s.unsaved, m.now)
	if s.shown != nil {
		p.Session = &picturedSession{Name: s.shown.Metadata.Name, Seconds: m.seconds, Gaps: m.gaps}
		p.State, p.Message = sessionState(s.shown, h, m)
		p.Tracks = tracksOf(s.shown, h, p.State, m.now)
		reported, _ := conditions.Find(s.shown.Status.Conditions, conditionCapturing)
		p.Muted = p.State == stateRecording && reported.Reason == reasonSourceMuted
	} else {
		p.State, p.Message = idleState(s, m)
		if p.State == stateReady && !m.cantStart {
			for _, track := range s.tracks {
				p.Tracks = append(p.Tracks, picturedTrack{Name: track.Name, Number: track.Number})
			}
		}
	}
	p.NoKeyboard, p.NoPads = m.keyboardLost, m.padsLost
	switch {
	case m.complaint != "":
		p.Message = m.complaint
	case p.Message == "" && m.keyboardLost:
		p.Message = "No keyboard found"
	}
	return p
}

func idleState(s sight, m moment) (state, message string) {
	switch {
	case !m.reachable:
		return stateUnknown, messageNoAPIServer
	case s.recorder == nil:
		return stateUnknown, "This screen's Recorder was deleted"
	case s.blocked != "":
		return stateReady, messageNoStart + s.blocked
	}
	return stateReady, ""
}

// sessionState trusts the recorder more than the API server about whether
// audio is being saved, because the recorder is the one that saves it.
func sessionState(r *recording.Recording, h hearing, m moment) (state, message string) {
	heard := h.current(m.now)
	saves := heard != nil && heard.Capturing
	reported, _ := conditions.Find(r.Status.Conditions, conditionCapturing)
	switch {
	case !m.reachable && saves && r.Active():
		return stateRecording, messageNoAPIServer + ", so the space bar can't stop the recording"
	case !m.reachable:
		return stateUnknown, messageNoAPIServer
	case !r.Active():
		if m.now.Sub(m.since) < patience {
			return stateStopping, ""
		}
		if r.Status.EndedAt == nil {
			return stateStopping, "Waiting for the recording to stop"
		}
		archive, _ := conditions.Find(r.Status.Conditions, conditionArchived)
		return stateStopping, archive.Message
	case saves:
		return stateRecording, warningOf(r, h, m.now)
	case r.Status.RecorderAddress != "" && heard == nil:
		if r.Status.StartedAt == nil && h.state == nil && !h.lost && m.now.Sub(h.since) < firstContact {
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
		return stateStarting, "Waiting for the recording to start"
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
		return "Less than an hour of disk space left"
	case limited && due.Sub(now) < limitWarning:
		return fmt.Sprintf("Recording stops at %s, at the %s limit", clock(r, due), r.Spec.MaxDuration)
	}
	return ""
}

func tracksOf(r *recording.Recording, h hearing, state string, now time.Time) []picturedTrack {
	if r.Status.Snapshot == nil {
		return nil
	}
	var tracks []picturedTrack
	for _, track := range r.Status.Snapshot.Tracks {
		tracks = append(tracks, picturedTrack{Name: track.Name, Number: track.Number})
	}
	if state == stateRecording && len(h.peaks) == len(tracks) && now.Sub(h.peaksAt) <= levelsContact {
		for index := range tracks {
			tracks[index].Peak = &h.peaks[index]
			if len(h.rms) == len(tracks) {
				tracks[index].RMS = &h.rms[index]
			}
		}
	}
	return tracks
}

// lastOf says what became of a session that ended, and nil when there is
// none.
func lastOf(r *recording.Recording, now time.Time) *picturedLast {
	if r == nil {
		return nil
	}
	last := &picturedLast{State: lastSaving, Directory: r.Status.Archive.Directory}
	found := troubleOf(r)
	switch {
	case recordedNothing(r):
		last.State = lastEmpty
	case inArchive(r):
		last.State = lastSaved
	case found.kind == needsPerson:
		last.State, last.Message = lastFailed, found.message
	case found.retryAt != nil:
		// The time comes first, because the screen cuts the end of a text
		// that is too long for it.
		again := "Trying again"
		if !now.Before(*found.retryAt) {
			again = "Was due to try again"
		}
		last.Message = fmt.Sprintf("%s at %s. %s", again, clock(r, *found.retryAt), found.message)
	default:
		last.Message = found.message
	}
	return last
}

// clock returns the time of day in a session's time zone.
func clock(r *recording.Recording, at time.Time) string {
	where, err := zone(r.Spec.TimeZone)
	if err != nil {
		where = time.UTC
	}
	return at.In(where).Format("15:04")
}

// lengthOf returns the seconds of audio in a state, rounded to what the
// screen shows.
func lengthOf(s recorderState) float64 {
	if s.SampleRate <= 0 {
		return 0
	}
	return math.Round(float64(s.Frames)/float64(s.SampleRate)*10) / 10
}
