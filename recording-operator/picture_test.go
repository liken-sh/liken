package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// activeSession returns a Recording of the Studio whose recorder has saved
// audio since sessionStart.
func activeSession(changes ...func(*recording.Recording)) *recording.Recording {
	started := sessionStart
	r := tuesdayPractice(func(r *recording.Recording) {
		r.Status = recording.Status{
			StartedAt: &started, RecorderAddress: "10.0.0.1:8080",
			Snapshot:   &recording.Snapshot{TakenAt: started, Tracks: []recording.Channel{{Number: 1, Name: "kick"}}},
			Conditions: []conditions.Condition{capturing(conditions.True, waiting{reasonSavingAudio, "The recorder saves 1 channel"})},
		}
	})
	for _, change := range changes {
		change(&r)
	}
	return &r
}

func reports(status conditions.Status, reason, message string) func(*recording.Recording) {
	return func(r *recording.Recording) {
		r.Status.Conditions = []conditions.Condition{capturing(status, waiting{reason, message})}
	}
}

func withoutAudio(r *recording.Recording) {
	r.Status.StartedAt, r.Status.Conditions = nil, []conditions.Condition{capturing(conditions.False, waiting{reasonRecorderStarting, "The pod is starting"})}
}

func withoutRecorder(r *recording.Recording) { r.Status.RecorderAddress = "" }

// The word of the recorder counts for whether audio is being saved. When
// nobody can say, the screen doesn't guess.
func TestTheStateOfASession(t *testing.T) {
	now := sessionStart.Add(time.Hour)
	hears := func(age time.Duration, state recorderState) hearing {
		return hearing{since: sessionStart, state: &state, stateAt: now.Add(-age)}
	}
	saves := recorderState{Capturing: true, StartedAt: &sessionStart, Frames: 48000, SampleRate: 48000}
	stalls := recorderState{Reason: "OutboxStalled", Message: "The disk stalls", StartedAt: &sessionStart}
	connects := recorderState{Reason: "Connecting", Message: "Waiting for PipeWire"}
	ends := func(r *recording.Recording) { r.Status.EndedAt = &now }
	cases := []struct {
		name    string
		session *recording.Recording
		heard   hearing
		away    bool
		since   time.Duration
		state   string
		words   string
	}{
		{"saves audio", activeSession(), hears(second, saves), false, time.Hour, stateRecording, ""},
		{"saves audio while the API server is away", activeSession(), hears(second, saves), true, time.Hour, stateRecording, "can't end the session"},
		{"saves nothing while the API server is away", activeSession(), hears(second, stalls), true, time.Hour, stateUnknown, messageNoAPIServer},
		{"has said nothing for a while", activeSession(), hears(6*second, saves), false, time.Hour, stateUnknown, messageNoRecorder},
		{"saves nothing", activeSession(), hears(9*second, stalls), false, time.Hour, stateInterrupted, "The disk stalls"},
		{"saves nothing and is silent", activeSession(), hears(13*second, stalls), false, time.Hour, stateUnknown, messageNoRecorder},
		{"has no pod any more", activeSession(withoutRecorder, reports(conditions.False, reasonRecorderEnded, "The kubelet ended the pod")), hearing{}, false, time.Hour, stateInterrupted, "The kubelet ended the pod"},
		{"was never heard, and has audio", activeSession(), hearing{since: now}, false, 0, stateUnknown, messageNoRecorder},
		{"has just started", activeSession(withoutAudio), hearing{since: now.Add(-second)}, false, second, stateStarting, ""},
		{"started and never answered", activeSession(withoutAudio), hearing{since: now.Add(-6 * second)}, false, 6 * second, stateUnknown, messageNoRecorder},
		{"connects", activeSession(withoutAudio), hears(second, connects), false, second, stateStarting, ""},
		{"connects for long", activeSession(withoutAudio), hears(second, connects), false, patience, stateStarting, "Waiting for PipeWire"},
		{"has no pod yet", activeSession(withoutAudio, withoutRecorder), hearing{}, false, second, stateStarting, ""},
		{"can't be scheduled", activeSession(withoutAudio, withoutRecorder, reports(conditions.False, reasonUnschedulable, "0/1 nodes")), hearing{}, false, second, stateStarting, "0/1 nodes"},
		{"waits for another session", activeSession(withoutAudio, withoutRecorder, reports(conditions.False, reasonSourceHeldByRecording, "Another Recording has it")), hearing{}, false, second, stateStarting, "Another Recording"},
		{"stops", activeSession(ends), hears(second, saves), false, second, stateStopping, ""},
		{"stops, and nobody knows", activeSession(ends), hears(second, saves), true, second, stateUnknown, messageNoAPIServer},
		{"doesn't stop", activeSession(func(r *recording.Recording) { r.Spec.Armed = new(false) }), hears(second, saves), false, patience, stateStopping, "The operator hasn't stopped"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := practice()
			got := draw(sight{recorder: &recorder, shown: c.session}, c.heard, moment{now: now, reachable: !c.away, since: now.Add(-c.since)})
			if got.State != c.state || !strings.Contains(got.Message, c.words) || c.words == "" && got.Message != "" {
				t.Errorf("the screen shows %s with %q, want %s with %q", got.State, got.Message, c.state, c.words)
			}
		})
	}
}

// A warning is for what a person can still prevent.
func TestTheWarningsDuringASession(t *testing.T) {
	limit := func(r *recording.Recording) { r.Spec.MaxDuration = "2h" }
	cases := []struct {
		name    string
		session *recording.Recording
		after   time.Duration
		heard   outboxWarnings
		want    string
	}{
		{"nothing to say", activeSession(limit), time.Hour, outboxWarnings{}, ""},
		{"a muted Source", activeSession(reports(conditions.False, reasonSourceMuted, "The Source is muted")), time.Hour, outboxWarnings{low: "x"}, "The Source is muted"},
		{"a slow disk", activeSession(), time.Hour, outboxWarnings{slow: "The disk is slow"}, "The disk is slow"},
		{"near the limit", activeSession(limit), 106 * time.Minute, outboxWarnings{}, "The session ends at 21:15, when it reaches its limit of 2h"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := warningOf(c.session, hearing{warnings: c.heard}, sessionStart.Add(c.after)); got != c.want {
				t.Errorf("the warning is %q, want %q", got, c.want)
			}
		})
	}
}

// The one that has the microphones comes first, because the others wait.
func TestWhichSessionTheScreenShows(t *testing.T) {
	named := func(name string, changes ...func(*recording.Recording)) recording.Recording {
		r := *activeSession(changes...)
		r.Metadata.Name = name
		return r
	}
	over := func(r *recording.Recording) {
		r.Status.EndedAt, r.Status.RecorderAddress = &sessionStart, ""
	}
	later := func(r *recording.Recording) {
		r.Status.Snapshot = &recording.Snapshot{TakenAt: sessionStart.Add(time.Hour)}
	}
	empty := func(r *recording.Recording) {
		r.Status.Conditions = []conditions.Condition{archived(conditions.True, waiting{reasonNothingRecorded, ""})}
	}
	elsewhere := func(r *recording.Recording) { r.Spec.Studio = "garage" }
	cases := []struct {
		name        string
		recordings  []recording.Recording
		shown, last string
	}{
		{"none", nil, "", ""},
		{"another Studio's", []recording.Recording{named("a", elsewhere)}, "", ""},
		{"one that waits and one with audio", []recording.Recording{named("a", withoutAudio), named("b", later)}, "b", ""},
		{"one that finishes and a new one", []recording.Recording{named("a", func(r *recording.Recording) { r.Status.EndedAt = &sessionStart }), named("b", withoutAudio, later)}, "b", ""},
		{"one that finishes", []recording.Recording{named("a", func(r *recording.Recording) { r.Status.EndedAt = &sessionStart })}, "a", ""},
		{"the newest that is over", []recording.Recording{named("a", over, later), named("b", over)}, "", "a"},
		{"one that recorded nothing", []recording.Recording{named("a", over, later, empty), named("b", over)}, "", "b"},
	}
	nameOf := func(r *recording.Recording) string {
		if r == nil {
			return ""
		}
		return r.Metadata.Name
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			shown, last := sessionsOf(studioName, c.recordings)
			if nameOf(shown) != c.shown || nameOf(last) != c.last {
				t.Errorf("shows %q after %q, want %q after %q", nameOf(shown), nameOf(last), c.shown, c.last)
			}
		})
	}
}

// The recorder ends GET /levels before GET /state says why, so the end of
// the levels alone means nothing.
func TestASessionWithoutLevelsIsStillRecording(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.startSession()
		if r.picture(t).Tracks[0].Peak == nil {
			t.Fatal("the track has no peak while the recorder sends levels")
		}
		r.recorders.change(func() { r.recorders.levels = `{"peaks":[]}` })
		wait(second / 2)
		r.expectPicture(t, stateRecording)
		if got := r.picture(t).Tracks; len(got) != 4 || got[0].Peak != nil {
			t.Errorf("the tracks are %+v, want four without a peak", got)
		}
	})
}

// The length doesn't fall back to zero when the recorder starts again.
func TestTheLengthSurvivesTheRecorder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.startSession()
		r.recorders.setDown(true)
		r.api.edit(podsKind, pressedKey+"-recorder", func(p object) { p["status"] = object{"phase": "Failed", "reason": "Evicted"} })
		wait(3 * second)
		r.expectPicture(t, stateInterrupted, "Evicted")
		if got := r.picture(t).Session.Seconds; got != 83.4 {
			t.Errorf("the length is %v seconds, want the last known 83.4", got)
		}
	})
}

func TestTheScreenIsReadyAfterTheTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(p object) { p["spec"].(object)["maxDuration"] = "1m" })
		})
		r.startSession()
		r.expectPicture(t, stateRecording, "limit of 1m")
		wait(time.Minute)
		r.expectPicture(t, stateReady)
	})
}

func TestTheNameOfASession(t *testing.T) {
	cases := []struct{ name, recorder, zone, want string }{
		{"in the Recorder's time zone", "practice", "America/New_York", "practice-2026-12-21-191502"},
		{"without a time zone", "practice", "", "practice-2026-12-22-001502"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := practice(func(r *recording.Recorder) { r.Metadata.Name, r.Spec.TimeZone = c.recorder, c.zone })
			if got := sessionName(&r, sessionStart); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	long := practice(func(r *recording.Recorder) { r.Metadata.Name = strings.Repeat("a", 253) })
	if got := sessionName(&long, sessionStart); len(got) > maxChildName || !strings.HasSuffix(got, "-2026-12-21-191502") {
		t.Errorf("got %q with %d characters, want at most %d and the time", got, len(got), maxChildName)
	}
}
