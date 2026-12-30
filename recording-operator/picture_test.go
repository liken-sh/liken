package main

import (
	"slices"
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
			Snapshot:   &recording.Snapshot{TakenAt: started, Tracks: []recording.Track{{Number: 1, Name: "kick"}}},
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
	t.Parallel()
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
		{"saves audio while the API server is away", activeSession(), hears(second, saves), true, time.Hour, stateRecording, "can't stop the recording"},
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
		{"doesn't stop", activeSession(func(r *recording.Recording) { r.Spec.Armed = new(false) }), hears(second, saves), false, patience, stateStopping, "Waiting for the recording to stop"},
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

// The screen puts these two in its header, whatever the message is about.
func TestTheFaultsOfTheWholeRoom(t *testing.T) {
	t.Parallel()
	now := sessionStart.Add(time.Hour)
	saves := hearing{state: &recorderState{Capturing: true}, stateAt: now}
	stalls := hearing{state: &recorderState{Reason: "DiskStalled", Message: "The disk stalls"}, stateAt: now}
	muted := activeSession(reports(conditions.False, reasonSourceMuted, "The Source is muted"))
	cases := []struct {
		name             string
		session          *recording.Recording
		heard            hearing
		lost             bool
		silent, noButton bool
	}{
		{"nothing is wrong", activeSession(), saves, false, false, false},
		{"a muted Source", muted, saves, false, true, false},
		{"a muted Source that saves nothing", muted, stalls, false, false, false},
		{"no keyboard", activeSession(), saves, true, false, true},
		{"no keyboard between sessions", nil, hearing{}, true, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := practice()
			got := draw(sight{recorder: &recorder, shown: c.session}, c.heard,
				moment{now: now, reachable: true, since: now.Add(-time.Hour), keyboardLost: c.lost, complaint: "Something else"})
			if got.Muted != c.silent || got.NoKeyboard != c.noButton {
				t.Errorf("muted is %t and no_keyboard is %t, want %t and %t", got.Muted, got.NoKeyboard, c.silent, c.noButton)
			}
		})
	}
}

// A warning is for what a person can still prevent.
func TestTheWarningsDuringASession(t *testing.T) {
	t.Parallel()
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
		{"near the limit", activeSession(limit), 106 * time.Minute, outboxWarnings{}, "Recording stops at 21:15, at the 2h limit"},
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
// Of the ones that are over, the newest is the last one. An older one that
// isn't archived is reported next to it, because its audio is only in the
// outbox.
func TestWhichSessionTheScreenShows(t *testing.T) {
	t.Parallel()
	type change = func(*recording.Recording)
	named := func(name string, changes ...change) recording.Recording {
		r := *activeSession(changes...)
		r.Metadata.Name = name
		return r
	}
	at := func(hours int) time.Time { return sessionStart.Add(time.Duration(hours) * time.Hour) }
	over := func(hours int) change {
		return func(r *recording.Recording) {
			end := at(hours)
			r.Status.EndedAt, r.Status.RecorderAddress = &end, ""
			r.Status.Snapshot = &recording.Snapshot{TakenAt: end.Add(-time.Minute)}
			r.Status.Conditions = []conditions.Condition{archived(conditions.True, waiting{reasonFilesVerified, ""})}
		}
	}
	later := func(r *recording.Recording) { r.Status.Snapshot = &recording.Snapshot{TakenAt: at(1)} }
	early := func(r *recording.Recording) { r.Status.Snapshot = &recording.Snapshot{TakenAt: at(-1)} }
	stops := func(r *recording.Recording) { r.Status.EndedAt = &sessionStart }
	unsaved := func(why waiting) change {
		return func(r *recording.Recording) {
			r.Status.Conditions = []conditions.Condition{archived(conditions.False, why)}
		}
	}
	fails := func(retry *time.Time) change {
		return func(r *recording.Recording) {
			unsaved(waiting{"CopyFailed", "The archive is full"})(r)
			r.Status.Archive.Failure = &recording.Failure{Command: commandArchive, Message: "The archive is full", RetryAt: retry}
		}
	}
	due := at(9)
	empty := func(r *recording.Recording) {
		r.Status.Conditions = []conditions.Condition{archived(conditions.True, waiting{reasonNothingRecorded, ""})}
	}
	// waited never got the interface, so it has no snapshot and no end.
	waited := func(hours int) change {
		return func(r *recording.Recording) {
			r.Spec.Armed, r.Status = new(false), recording.Status{}
			empty(r)
			r.Status.Conditions[0].LastTransitionTime = at(hours)
		}
	}
	elsewhere := func(r *recording.Recording) { r.Spec.Studio = "garage" }
	marked := func(r *recording.Recording) { r.Status.Archive.Markers = markersHash(nil) }
	cases := []struct {
		name                 string
		recordings           []recording.Recording
		shown, last, unsaved string
	}{
		{"none", nil, "", "", ""},
		{"another Studio's", []recording.Recording{named("a", elsewhere), named("b", over(1), fails(nil), elsewhere)}, "", "", ""},
		{"one that waits and one with audio", []recording.Recording{named("a", withoutAudio), named("b", later)}, "b", "", ""},
		{"one that finishes and a new one", []recording.Recording{named("a", stops), named("b", withoutAudio, later)}, "b", "", ""},
		{"one that finishes", []recording.Recording{named("a", stops)}, "a", "", ""},
		{"the newest that is over", []recording.Recording{named("a", over(2)), named("b", over(1))}, "", "a", ""},
		{"one that waited long and ended first", []recording.Recording{named("a", over(1)), named("b", over(2), early)}, "", "b", ""},
		{"one that recorded nothing", []recording.Recording{named("a", over(2), empty), named("b", over(1))}, "", "a", ""},
		{"one that never got the interface", []recording.Recording{named("a", waited(2)), named("b", over(1))}, "", "a", ""},
		{"only the newest is unsaved", []recording.Recording{named("a", over(2), fails(nil)), named("b", over(1))}, "", "a", ""},
		{"an older one needs a person", []recording.Recording{named("a", over(1), fails(nil)), named("b", over(2), fails(&due)), named("c", over(3))}, "", "c", "a"},
		{"an older one is tried again", []recording.Recording{named("a", over(1), fails(&due)), named("b", over(2), empty), named("c", over(3))}, "", "c", "a"},
		{"an older one lost its outbox", []recording.Recording{named("a", over(1), unsaved(waiting{reasonOutboxMissing, ""})), named("b", over(2), fails(&due)), named("c", over(3))}, "", "c", "a"},
		{"the Job of an older one can't start", []recording.Recording{named("a", over(1), unsaved(waiting{reasonContainerWaiting, ""})), named("b", over(2))}, "", "b", "a"},
		{"an older one is being saved", []recording.Recording{named("a", over(1), unsaved(waiting{reasonCopying, ""})), named("b", over(2))}, "", "b", ""},
		{"an older one has only old markers", []recording.Recording{named("a", over(1), fails(nil), marked), named("b", over(2))}, "", "b", ""},
		{"both are unsaved", []recording.Recording{named("a", over(1), fails(nil)), named("b", over(2), fails(&due))}, "", "b", "a"},
		{"the newest needs a person and an older one is tried again", []recording.Recording{named("a", over(1), fails(&due)), named("b", over(2), fails(nil))}, "", "b", "a"},
		{"two older ones are tried again", []recording.Recording{named("a", over(1), fails(&due)), named("b", over(2), fails(&due)), named("c", over(3))}, "", "c", "b"},
		{"an older one during a session", []recording.Recording{named("a", over(-2), fails(nil)), named("b", over(-1)), named("c")}, "c", "b", "a"},
	}
	nameOf := func(r *recording.Recording) string {
		if r == nil {
			return ""
		}
		return r.Metadata.Name
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			shown, last, unsaved := sessionsOf(studioName, c.recordings)
			got := []string{nameOf(shown), nameOf(last), nameOf(unsaved)}
			if want := []string{c.shown, c.last, c.unsaved}; !slices.Equal(got, want) {
				t.Errorf("the shown, the last, and the unsaved session are %q, want %q", got, want)
			}
		})
	}
}

// A person who reads that a session isn't saved wants to know whether to
// do something about it. The time is the one on their clock.
func TestWhatBecameOfASession(t *testing.T) {
	t.Parallel()
	const directory = "practice-room/2026-12-21-1740"
	now := sessionStart
	fails := func(command string, retry time.Duration) func(*recording.Recording) {
		return func(r *recording.Recording) {
			due := now.Add(retry)
			r.Status.Archive.Failure = &recording.Failure{Command: command, Reason: "CopyFailed", Message: "The archive is full", RetryAt: &due}
			r.Status.Conditions = []conditions.Condition{archived(conditions.False, failed(r.Status.Archive.Failure))}
		}
	}
	unsaved := func(reason, message string) func(*recording.Recording) {
		return func(r *recording.Recording) {
			r.Status.Conditions = []conditions.Condition{archived(conditions.False, waiting{reason, message})}
		}
	}
	cases := []struct {
		name    string
		state   string
		change  func(*recording.Recording)
		want    string
		message string
	}{
		{"saved", lastSaved, func(*recording.Recording) {}, lastSaved, ""},
		{"being saved", lastSaving, unsaved(reasonCopying, "The Job is moving the session"), lastSaving, ""},
		{"needs a person", lastFailed, func(*recording.Recording) {}, lastFailed, "The archive already has another kick.wav"},
		{"is tried again later", lastFailed, fails(commandArchive, 20*time.Minute), lastSaving, "Trying again at 19:35. The archive is full"},
		{"is being tried again", lastFailed, fails(commandArchive, -time.Minute), lastSaving, "Was due to try again at 19:14. The archive is full"},
		{"can't start its Job", lastSaving, unsaved(reasonContainerWaiting, "The share can't be mounted"), lastSaving, "The share can't be mounted"},
		{"lost its outbox", lastSaving, unsaved(reasonOutboxMissing, "The outbox claim doesn't exist"), lastFailed, "The outbox claim doesn't exist"},
		{"is being discarded", lastFailed, fails(commandDiscard, time.Minute), lastSaving, ""},
		{"gets other markers", lastSaved, unsaved(reasonMarkersChanged, "The Job is writing the current markers"), lastSaved, ""},
		{"can't get other markers", lastSaved, func(r *recording.Recording) {
			fails(commandArchive, 0)(r)
			r.Status.Archive.Failure.RetryAt = nil
		}, lastSaved, ""},
		{"gets other markers later", lastSaved, fails(commandArchive, time.Minute), lastSaved, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.addEnded(c.state, directory, c.change)
				r := stored[recording.Recording](t, w.api, recordingsKind, namespace+"/earlier-practice")
				if got, want := *lastOf(&r, now), (picturedLast{State: c.want, Directory: directory, Message: c.message}); got != want {
					t.Errorf("the last session is %+v, want %+v", got, want)
				}
			})
		})
	}
}

// Nobody would look for a session that failed days ago if the screen went
// dark after the next one. The person who just played also wants to know what
// became of that take.
func TestAFailedArchiveKeepsTheScreenLitAfterTheNextSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, darkAfter("1m"), func(w *world) { w.addEnded(lastFailed, "practice-room/a") })
		r.cluster.runs = []jobRun{archives(t)}
		r.startSession()
		r.tap()
		wait(10 * time.Minute)
		r.expectLit(t, stateReady)
		if last := r.picture(t).Last; last == nil || last.State != lastSaved {
			t.Errorf("the last session is %+v, want the one that was just saved", last)
		}
		if older := r.picture(t).Unsaved; older == nil || older.State != lastFailed || older.Directory != "practice-room/a" {
			t.Errorf("the unsaved session is %+v, want the one that failed in practice-room/a", older)
		}
	})
}

// The person played, and the session before it is no answer to what became
// of this one.
func TestASessionWithoutAudioIsNoSuccess(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		before func(*world)
	}{
		{"the recorder saved nothing", func(*world) {}},
		{"the interface was never free", func(w *world) { w.api.put(sourcesKind, readySource(withMute(true))) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, darkAfter("1m"), c.before, func(w *world) { w.addEnded(lastSaved, "practice-room/a") })
				r.cluster.runs = []jobRun{recordsNothing(t)}
				r.tap()
				wait(3 * second)
				r.expectPicture(t, stateStarting)
				r.tap()
				wait(3 * second)
				r.expectLit(t, stateReady)
				if last := r.picture(t).Last; last == nil || *last != (picturedLast{State: lastEmpty}) {
					t.Errorf("the last session is %+v, want one without audio", last)
				}
				wait(time.Minute)
				r.expectDark(t)
			})
		})
	}
}

// The recorder ends GET /levels before GET /state says why, so the end of
// the levels alone means nothing.
func TestASessionWithoutLevelsIsStillRecording(t *testing.T) {
	t.Parallel()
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

// A recorder that ends without a word may have saved nothing for seconds,
// and nobody would play that take again if the screen said Recording.
func TestTheScreenStopsSayingRecordingWhenTheRecorderDies(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t)
		r.startSession()
		r.expectPicture(t, stateRecording)
		r.recorders.setDown(true)
		synctest.Wait()
		r.expectPicture(t, stateUnknown, messageNoRecorder)
		if got := r.picture(t).Session.Seconds; got != 83.4 {
			t.Errorf("the length is %v seconds, want the last known 83.4", got)
		}
		r.recorders.setDown(false)
		wait(second)
		r.expectPicture(t, stateRecording)
	})
}

// The length doesn't fall back to zero when the recorder starts again.
func TestTheLengthSurvivesTheRecorder(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) {
			w.api.edit(recordersKind, practiceKey, func(p object) { p["spec"].(object)["maxDuration"] = "1m" })
		})
		r.startSession()
		r.expectPicture(t, stateRecording, "at the 1m limit")
		wait(time.Minute)
		r.expectPicture(t, stateReady)
	})
}

func TestTheNameOfASession(t *testing.T) {
	t.Parallel()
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
