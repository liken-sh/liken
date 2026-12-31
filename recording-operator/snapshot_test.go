package main

import (
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

func withSpec(change func(*recording.Spec)) recording.Recording {
	return tuesdayPractice(func(r *recording.Recording) { change(&r.Spec) })
}

// unready gives a Studio another Ready condition.
func unready(status conditions.Status, generation int64) func(*studio.Studio) {
	return func(s *studio.Studio) {
		s.Status.Conditions = []conditions.Condition{{Type: studio.ConditionReady, Status: status, ObservedGeneration: generation, Reason: "SourceNotReady", Message: "The mixer is off"}}
	}
}

func atVolume(percent int) func(*audioSource) {
	return func(s *audioSource) { s.Status.Observed.Volume = &percent }
}

func withMute(mute bool) func(*audioSource) {
	return func(s *audioSource) { s.Status.Observed.Mute = &mute }
}

// While a session waits, the operator creates nothing for it and takes no
// snapshot, so a later edit of the Studio still counts.
func TestASessionWaitsBeforeItArms(t *testing.T) {
	t.Parallel()
	desk := func(s *studio.Studio) {
		s.Spec.Sources = append(s.Spec.Sources, studio.SourceEntry{Name: "desk", Source: &studio.SourceSelector{}, Channels: []studio.Channel{{Number: 1, Name: "synth"}}})
	}
	cases := []struct {
		name      string
		studio    studio.Studio
		source    audioSource
		recording recording.Recording
		reason    string
		words     []string
	}{
		{"the Studio doesn't exist", practiceRoom(), readySource(), withSpec(func(s *recording.Spec) { s.Studio = "garage" }), reasonStudioNotFound, []string{"garage", namespace}},
		{"the Studio isn't ready", practiceRoom(unready(conditions.False, 1)), readySource(), tuesdayPractice(), reasonStudioNotReady, []string{"SourceNotReady", "The mixer is off"}},
		{"the Studio was ready for an older spec", practiceRoom(unready(conditions.True, 0)), readySource(), tuesdayPractice(), reasonStudioNotReady, []string{"generation 0"}},
		{"a channel doesn't exist", practiceRoom(), readySource(), withSpec(func(s *recording.Spec) { s.Channels.Include = []string{"bass"} }), reasonChannelNotFound, []string{"bass"}},
		{"the Studio's names are wrong", practiceRoom(func(s *studio.Studio) { s.Spec.Groups[0].Members = []string{"bass"} }), readySource(), tuesdayPractice(), studio.ReasonUnknownMember, []string{"bass"}},
		{"nothing is selected", practiceRoom(), readySource(), withSpec(func(s *recording.Spec) { s.Channels.Exclude = []string{"drums", "vocal"} }), reasonNoChannels, nil},
		{"the channels are on two interfaces", practiceRoom(desk), readySource(), withSpec(func(s *recording.Spec) { s.Channels = recording.Channels{} }), reasonSeveralSources, []string{"kick is on rack", "synth is on desk"}},
		{"the Source doesn't exist", practiceRoom(), readySource(func(s *audioSource) { s.Metadata.Name = "other" }), tuesdayPractice(), reasonSourceNotFound, []string{sourceName}},
		{"the Source is muted", practiceRoom(), readySource(withMute(true)), tuesdayPractice(), reasonSourceMuted, []string{"spec.mute"}},
		{"the Source is quieter", practiceRoom(), readySource(atVolume(80)), tuesdayPractice(), reasonSourceVolumeNotUnity, []string{"80%", "spec.volume to 100"}},
		{"the time zone is unknown", practiceRoom(), readySource(), withSpec(func(s *recording.Spec) { s.TimeZone = "America/Gotham" }), reasonTimeZoneUnknown, []string{"America/Gotham"}},
		{"the time zone is the container's", practiceRoom(), readySource(), withSpec(func(s *recording.Spec) { s.TimeZone = "Local" }), reasonTimeZoneUnknown, []string{"Local"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &world{api: startFakeAPI(t), recorders: startFakeRecorders(t)}
				w.cluster = newFakeCluster(w.api)
				w.api.put(studiosKind, c.studio)
				w.api.put(sourcesKind, c.source)
				w.api.put(recordingsKind, c.recording)
				w.run(t)
				r := w.recording(t)
				expect(t, r, conditionCapturing, conditions.False, c.reason, c.words...)
				expectPhase(t, r, recording.Pending)
				if created := w.api.count("create "); created != 0 || r.Status.Snapshot != nil {
					t.Errorf("the operator created %d objects and took the snapshot %+v, want neither", created, r.Status.Snapshot)
				}
			})
		})
	}
}

// A Source reports its level only while something streams from it, or
// after audio-operator wrote one.
func TestASourceThatReportsUnityOrNothingIsUnaltered(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		source audioSource
	}{
		{"nothing", readySource()},
		{"unmuted at 100%", readySource(withMute(false), atVolume(100))},
		{"only unmuted", readySource(withMute(false))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.source.altered(); got != nil {
				t.Errorf("got %+v, want nil", got)
			}
		})
	}
}

// The session goes on when what it waited for arrives.
func TestAWaitEnds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		from func(*world)
		to   func(*world)
	}{
		{"the Studio becomes ready", func(w *world) { w.api.put(studiosKind, practiceRoom(unready(conditions.False, 1))) }, func(w *world) { w.api.put(studiosKind, practiceRoom()) }},
		{"the Source is unmuted", func(w *world) { w.api.put(sourcesKind, readySource(withMute(true))) }, func(w *world) { w.api.put(sourcesKind, readySource(withMute(false))) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.from(w)
				w.arm(t)
				c.to(w)
				w.wait(second)
				w.say(lineCapturing)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
			})
		})
	}
}

func TestAClusterWithoutTheStudioKind(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) { a.missing[studiosKind] = true })
		w.arm(t)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonStudioKindMissing, "Install studio-operator")
	})
}

// A session has the wiring that it started with, whatever happens to the
// Studio.
func TestAChangeOfTheStudioChangesNothingInASession(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		change func(*world)
	}{
		{"edited", func(w *world) {
			w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
				s.Spec.Sources[0].Channels = []studio.Channel{{Number: 7, Name: "kick"}}
				s.Spec.Groups = nil
			}))
		}},
		{"deleted", func(w *world) { w.api.remove(studiosKind, namespace+"/"+studioName) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				before := w.recording(t).Status.Snapshot
				c.change(w)
				w.wait(second)
				r := w.recording(t)
				expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio)
				if !reflect.DeepEqual(r.Status.Snapshot, before) {
					t.Errorf("the snapshot changed to %+v, want %+v", r.Status.Snapshot, before)
				}
				w.disarm()
				if got := w.session(t); len(got.Wiring.Channels) != 5 || len(got.Groups) != 2 {
					t.Errorf("session.yaml gets the wiring %+v and the groups %+v, want those of the start", got.Wiring, got.Groups)
				}
			})
		})
	}
}

// The tap says whether a fader of the mixer changes what the files hold.
func TestASessionSaysWhereTheMixerTakesEachChannel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
			s.Status.Sources[0].Channels = []studio.ChannelStatus{{Number: 1, Name: "kick", Tap: "PRE"}, {Number: 11, Name: "vocal", Tap: "POST"}}
		}))
		w.record(t)
		taps := map[string]string{}
		for _, track := range w.recording(t).Status.Snapshot.Tracks {
			taps[track.Name] = track.Tap
		}
		if taps["kick"] != "PRE" || taps["vocal"] != "POST" || taps["snare"] != "" {
			t.Errorf("the snapshot has the taps %v, want PRE for kick, POST for vocal, and none for snare", taps)
		}
	})
}

// Another copy of the operator can run on a machine whose clock is behind.
func TestANewSnapshotComesAfterEveryOther(t *testing.T) {
	t.Parallel()
	ahead := time.Now().Add(time.Hour).UTC()
	c := &cluster{recordings: []recording.Recording{
		{Status: recording.Status{Snapshot: &recording.Snapshot{TakenAt: ahead}}},
		{},
	}}
	if got := c.nextSnapshotTime(); !got.After(ahead) {
		t.Errorf("got %v, want a time after %v", got, ahead)
	}
}
