package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// darkAfter gives the Recorder a screen that goes dark after this time.
func darkAfter(value string) func(*world) {
	return func(w *world) {
		w.api.edit(recordersKind, practiceKey, func(r object) {
			r["spec"].(object)["screen"] = object{"resourceClaimTemplateName": screenTemplate, "darkAfter": value}
		})
	}
}

func mixerOff(s *studio.Studio) {
	s.Status.Conditions[0].Status, s.Status.Conditions[0].Reason, s.Status.Conditions[0].Message = "False", "SourceMissing", "The mixer is off"
}

func (r *room) expectDark(t *testing.T) {
	t.Helper()
	if got := r.picture(t); !got.Dark || got.State != stateReady || got.Message != "" {
		t.Errorf("the screen shows %s with the message %q, and dark is %v, want a dark Ready", got.State, got.Message, got.Dark)
	}
}

func (r *room) expectLit(t *testing.T, state string, words ...string) {
	t.Helper()
	r.expectPicture(t, state, words...)
	if r.picture(t).Dark {
		t.Errorf("the screen is dark in the state %s, want it lit", state)
	}
}

// Ready begins between two beats of control's loop here, so only a timer of
// its own can be on time.
func TestAReadyScreenGoesDarkAtItsTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, darkAfter("10m"), func(w *world) { w.api.put(studiosKind, practiceRoom(mixerOff)) })
		wait(time.Hour + second/2)
		r.expectLit(t, stateReady, "The mixer is off")
		r.api.put(studiosKind, practiceRoom())
		wait(10*time.Minute - time.Millisecond)
		r.expectLit(t, stateReady)
		wait(time.Millisecond)
		r.expectDark(t)
		wait(time.Hour)
		r.expectDark(t)
	})
}

// People rely on what the screen says during a session, and nobody would
// look at a black one to find out that something is wrong.
func TestWhatKeepsTheScreenLit(t *testing.T) {
	const short = "2s"
	cases := []struct {
		name   string
		after  string
		before func(*world)
		act    func(*room)
		state  string
	}{
		{"a session that starts", short, nil, func(r *room) { r.tap() }, stateStarting},
		{"a session that is recorded", short, nil, (*room).startSession, stateRecording},
		{"a session that is interrupted", short, nil, func(r *room) {
			r.startSession()
			r.recorders.sayText(stateLine(map[string]any{"reason": "SignalLost", "message": "No audio has arrived"}))
		}, stateInterrupted},
		{"a session that stops", short, nil, func(r *room) {
			r.cluster.lingers[pressedKey+"-recorder"] = true
			r.startSession()
			r.tap()
		}, stateStopping},
		{"a last session that is being saved", short, func(w *world) { w.addEnded(lastSaving, "practice-room/a") }, nil, stateReady},
		{"a last session that needs help", short, func(w *world) { w.addEnded(lastFailed, "practice-room/a") }, nil, stateReady},
		{"an API server that is away", short, nil, func(r *room) { r.api.server.SetDown(true); wait(2 * second) }, stateUnknown},
		{"a message", short, func(w *world) { w.api.put(studiosKind, practiceRoom(mixerOff)) }, nil, stateReady},
		{"a keyboard that is gone", short, nil, func(r *room) { r.setAbsent(true); wait(reopenDelay + second) }, stateReady},
		{"a time of zero", "0s", nil, func(*room) { wait(time.Hour) }, stateReady},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, darkAfter(c.after), orNothing(c.before))
				orNothing(c.act)(r)
				wait(4 * second)
				r.expectLit(t, c.state)
			})
		})
	}
}

func orNothing[T any](act func(T)) func(T) {
	if act == nil {
		return func(T) {}
	}
	return act
}

func TestWhatLightsADarkScreen(t *testing.T) {
	cases := []struct {
		name  string
		act   func(*room)
		state string
		words string
	}{
		{"a press that starts a session", func(r *room) { r.tap() }, stateStarting, ""},
		{"a press that the API server refuses", func(r *room) {
			r.api.change(func(a *fakeAPI) { a.overQuota[recordingsKind] = true })
			r.tap()
		}, stateReady, "had no effect"},
		{"a session that somebody else starts", func(r *room) { r.api.put(recordingsKind, tuesdayPractice()) }, stateStarting, ""},
		{"an API server that goes away", func(r *room) { r.api.server.SetDown(true); wait(second) }, stateUnknown, messageNoAPIServer},
		{"a mixer that goes off", func(r *room) { r.api.put(studiosKind, practiceRoom(mixerOff)) }, stateReady, "The mixer is off"},
		{"a keyboard that is unplugged", func(r *room) { r.setAbsent(true); wait(reopenDelay) }, stateReady, "keyboard"},
		{"a last session whose files are gone", func(r *room) { r.addEnded(lastFailed, "practice-room/a") }, stateReady, ""},
		{"a last session that is saved again", func(r *room) { r.addEnded(lastSaving, "practice-room/a") }, stateReady, ""},
		{"a time of zero", func(r *room) { darkAfter("0s")(r.world) }, stateReady, ""},
		{"a longer time", func(r *room) { darkAfter("1h")(r.world) }, stateReady, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRoom(t, darkAfter("10m"), func(w *world) { w.addEnded(lastSaved, "practice-room/a") })
				wait(10 * time.Minute)
				r.expectDark(t)
				c.act(r)
				wait(second / 4)
				r.expectLit(t, c.state, c.words)
			})
		})
	}
}

// The person at the keyboard sees at once that the key works, and not only
// when the API server has answered.
func TestAPressLightsTheScreenBeforeAnythingAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, darkAfter("2s"))
		r.expectDark(t)
		r.api.change(func(a *fakeAPI) { a.mute, a.frozen = true, true })
		r.tap()
		r.expectLit(t, stateReady)
		r.expectRecordings(t, 1, 1)
		wait(4 * second)
		r.expectLit(t, stateReady)
	})
}

// The press may have created a Recording whose answer got lost, so control
// goes on to look for one. That must not keep the screen lit for good.
func TestTheScreenGoesDarkAgainAfterAPressThatFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, darkAfter("10m"))
		wait(10 * time.Minute)
		r.api.change(func(a *fakeAPI) { a.refusals = 1 })
		r.tap()
		wait(complaintTime)
		r.expectLit(t, stateReady, "had no effect")
		r.expectRecordings(t, 0, 0)
		wait(10 * time.Minute)
		r.expectLit(t, stateReady)
		wait(2 * second)
		r.expectDark(t)
	})
}

func TestTheTimeStartsAgainWhenTheSessionIsSaved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, darkAfter("1m"))
		wait(time.Minute)
		r.expectDark(t)
		r.addEnded(lastSaving, "practice-room/a")
		wait(time.Hour)
		r.expectLit(t, stateReady)
		r.addEnded(lastSaved, "practice-room/a")
		wait(time.Minute - time.Millisecond)
		r.expectLit(t, stateReady)
		wait(time.Millisecond)
		r.expectDark(t)
	})
}

// This is a whole session, from a dark screen to the next one.
func TestASessionFromDarkToDark(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, darkAfter("1m"))
		wait(time.Minute)
		r.expectDark(t)
		r.cluster.runs = []jobRun{archives(t)}
		r.startSession()
		r.expectLit(t, stateRecording)
		r.tap()
		wait(30 * second)
		r.expectLit(t, stateReady)
		if last := r.picture(t).Last; last == nil || last.State != lastSaved {
			t.Fatalf("the last session is %+v, want it saved", last)
		}
		wait(time.Minute)
		r.expectDark(t)
		r.expectRecordings(t, 1, 0)
	})
}

func TestAShorterTimeAppliesToTheRunningScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, darkAfter("1h"))
		wait(10 * time.Minute)
		r.expectLit(t, stateReady)
		darkAfter("5m")(r.world)
		wait(second / 4)
		r.expectDark(t)
	})
}

// Without its screen the Recorder has no time either. The pod is about to
// end then.
func TestARecorderWithoutAScreenIsNeverDark(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRoom(t, func(w *world) {
			w.api.put(recordersKind, practice(func(p *recording.Recorder) { p.Spec.Screen = nil }))
		})
		wait(time.Hour)
		r.expectLit(t, stateReady)
	})
}
