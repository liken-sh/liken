package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const chordsJobKey = recordingKey + "-name-chords"

// archivedAt is the directory of a session in the archive.
const archivedAt = "practice-room/2026-12-21-1915"

func namingChords(inputs ...string) func(*recording.Recording) {
	return func(r *recording.Recording) { r.Spec.Chords = &recording.Chords{Inputs: inputs} }
}

// namesChords is a Job that wrote chords.yaml and put it into session.yaml.
func namesChords(t *testing.T) jobRun {
	run := archives(t)
	run.message = strings.Replace(run.message, `"session.yaml"`, `"chords.yaml","session.yaml"`, 1)
	run.chords = &jobRun{message: `{"model":"own-1"}`}
	return run
}

// nextJobs says how the next Jobs end. The API server runs already then.
func (w *world) nextJobs(runs ...jobRun) {
	w.api.change(func(*fakeAPI) { w.cluster.runs = runs })
}

// The room has a piano on two channels, which the Studio knows as an instrument, and a phone.
func withPiano(s *studio.Studio) {
	s.Spec.Sources[0].Channels = append(s.Spec.Sources[0].Channels,
		studio.Channel{Number: 13, Name: "piano-left"}, studio.Channel{Number: 14, Name: "piano-right"}, studio.Channel{Number: 17, Name: "phone-left"})
	s.Spec.Instruments = append(s.Spec.Instruments, studio.Instrument{Name: "piano", Returns: []string{"piano-left", "piano-right"}})
	s.Spec.BackingTracks = append(s.Spec.BackingTracks, studio.BackingTrack{Name: "phone", Channels: []string{"phone-left"}})
}

func everyChannel(r *recording.Recording) { r.Spec.Channels = recording.Channels{} }

func TestTheChordsOfASessionAreNamedAfterTheArchiveHasIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t, namingChords("vocal", "drums"))
		expect(t, w.recording(t), conditionChordsSaved, conditions.Unknown, reasonChordsPending, "after the archive has the session")
		w.disarm()
		if got := w.commands(); got != "archive" {
			t.Fatalf("the Jobs ran %q before the archive had the session, want archive alone", got)
		}
		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(second)
		w.expectSessionArchived(t)
		expect(t, w.recording(t), conditionChordsSaved, conditions.Unknown, reasonNamingChords, chordsJobKey[len(namespace)+1:])

		job := stored[job](t, w.api, jobsKind, chordsJobKey)
		finder := job.Spec.Template.Spec.InitContainers[0]
		want := []string{"name-chords", "--directory", archivedAt, "--uid", recordingUID, "--input", "vocal=vocal", "--input", "drums=kick,overhead-left,overhead-right"}
		if finder.Image != testImages.recorder || !slices.Equal(finder.Args, want) {
			t.Errorf("the container runs %s with %q, want %q", finder.Image, finder.Args, want)
		}
		w.cluster.finishJob(chordsJobKey, namesChords(t))
		w.wait(second)
		r := w.recording(t)
		w.expectSessionArchived(t)
		expect(t, r, conditionChordsSaved, conditions.True, reasonChordsSaved, "vocal and drums", archivedAt+"/chords.yaml", "own-1")
		if r.Status.Chords.File != archivedAt+"/chords.yaml" || r.Status.Chords.Model != "own-1" {
			t.Errorf("the status has %+v", r.Status.Chords)
		}
		w.wait(24 * time.Hour)
		if got := w.commands(); got != "archive name-chords" {
			t.Errorf("the Jobs ran %q, want each once", got)
		}
	})
}

// The second container writes session.yaml again, from the same session file as the archive.
func TestTheSessionFileOfTheChordsIsTheOneOfTheArchive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(songsKind, harbor())
		w.record(t, forSong, namingChords("vocal"))
		w.setMarkers("a good take")
		w.nextJobs(archives(t), namesChords(t))
		w.disarm()
		w.api.mu.Lock()
		defer w.api.mu.Unlock()
		if ran := w.cluster.ran; len(ran) != 2 || ran[0].session != ran[1].session || !strings.Contains(ran[1].session, "a good take") || !strings.Contains(ran[1].session, "Harbor Lights") {
			t.Errorf("the Jobs had the session files %+v, want the same twice", ran)
		}
	})
}

func TestTheTracksOfAnInput(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		inputs, tracks []string
		record         recording.Channels
		wrong          []string
	}{
		"a channel":                                {[]string{"vocal"}, []string{"vocal"}, recording.Channels{}, nil},
		"a group in a group":                       {[]string{"drums"}, []string{"kick snare overhead-left overhead-right"}, recording.Channels{}, nil},
		"an instrument":                            {[]string{"piano"}, []string{"piano-left piano-right"}, recording.Channels{}, nil},
		"a backing track":                          {[]string{"phone"}, []string{"phone-left"}, recording.Channels{}, nil},
		"the order is the one of the list":         {[]string{"phone", "kick"}, []string{"phone-left", "kick"}, recording.Channels{}, nil},
		"a group of which only a part is recorded": {[]string{"drums"}, []string{"kick"}, recording.Channels{Include: []string{"kick", "vocal"}}, nil},
		"a channel that isn't recorded":            {[]string{"vocal", "piano"}, []string{"vocal", ""}, recording.Channels{Include: []string{"vocal"}}, []string{"piano"}},
		"a name that nobody knows":                 {[]string{"banjo", "vocal"}, []string{"", "vocal"}, recording.Channels{}, []string{"banjo"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.put(studiosKind, practiceRoom(withPiano))
				w.record(t, namingChords(c.inputs...), func(r *recording.Recording) { r.Spec.Channels = c.record })
				r := w.recording(t)
				var tracks []string
				for _, each := range r.Status.Snapshot.Chords {
					tracks = append(tracks, strings.Join(each.Tracks, " "))
				}
				if !slices.Equal(tracks, c.tracks) {
					t.Errorf("the tracks are %q, want %q", tracks, c.tracks)
				}
				expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio)
				if len(c.wrong) > 0 {
					expect(t, r, conditionChordsSaved, conditions.False, reasonInputNotRecorded, append(c.wrong, "spec.chords.inputs", "spec.channels")...)
				}
			})
		})
	}
}

// The chords of the other inputs are saved, and the condition still says what is missing.
func TestAnInputThatTheSessionDoesNotHave(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t, namingChords("banjo", "vocal"))
		w.nextJobs(archives(t), namesChords(t))
		w.disarm()
		r := w.recording(t)
		w.expectSessionArchived(t)
		expect(t, r, conditionChordsSaved, conditions.False, reasonInputNotRecorded, "banjo", "the chords of vocal", "chords.yaml")
		if r.Status.Chords.File == "" {
			t.Error("the status has no file")
		}
	})
}

func TestASessionWithNothingToFindChordsIn(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		change func(*recording.Recording)
		runs   func(*testing.T) []jobRun
		reason string
	}{
		"nobody asked":         {func(*recording.Recording) {}, func(t *testing.T) []jobRun { return []jobRun{archives(t)} }, ""},
		"no input has tracks":  {namingChords("banjo"), func(t *testing.T) []jobRun { return []jobRun{archives(t)} }, reasonInputNotRecorded},
		"nothing was recorded": {namingChords("vocal"), func(t *testing.T) []jobRun { return []jobRun{recordsNothing(t)} }, reasonNothingRecorded},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				if name == "nothing was recorded" {
					w.arm(t, c.change)
				} else {
					w.record(t, c.change)
				}
				w.nextJobs(c.runs(t)...)
				w.disarm()
				r := w.recording(t)
				expectPhase(t, r, recording.Finished)
				if got := w.commands(); got != "archive" {
					t.Errorf("the Jobs ran %q, want archive alone", got)
				}
				if c.reason != "" {
					expect(t, r, conditionChordsSaved, conditions.False, c.reason)
				} else if _, found := conditions.Find(r.Status.Conditions, conditionChordsSaved); found {
					t.Error("the Recording has a condition about chords")
				}
			})
		})
	}
}

// A Recording of an operator from before the field has no chords in its snapshot, whatever its
// spec has.
func TestASessionOfAnOlderOperatorGetsNoChords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.edit(func(r object) { r["spec"].(object)["chords"] = object{"inputs": []any{"vocal"}} })
		w.nextJobs(archives(t))
		w.disarm()
		w.wait(time.Hour)
		if got := w.commands(); got != "archive" {
			t.Errorf("the Jobs ran %q, want archive alone", got)
		}
	})
}

func TestNamingTheChordsFails(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		run    jobRun
		reason string
		words  []string
		// again says that another Job starts by itself.
		again bool
	}{
		"the archive doesn't answer": {jobRun{chords: &jobRun{exitCode: exitRetry, message: `{"failed":[{"file":"chords.yaml","reason":"CopyFailed","message":"writing chords.yaml: Stale file handle"}]}`}}, "CopyFailed", []string{"Stale file handle", "The next Job starts at"}, true},
		"somebody else's file":       {jobRun{chords: &jobRun{exitCode: exitPerson, message: `{"failed":[{"file":"chords.yaml","reason":"NameConflict","message":"the archive already has a different file"}]}`}}, "NameConflict", []string{annotationRetryArchive}, false},
		"it has no memory":           {jobRun{chords: &jobRun{exitCode: 137}}, reasonJobFailed, []string{"137", "The next Job starts at"}, true},
		"session.yaml stays old":     {failsToCopy().after(`{"model":"own-1"}`), "CopyFailed", []string{"The next Job starts at"}, true},
		"an older recorder":          {jobRun{exitCode: exitRefused, message: "unknown field `tempo`", chords: &jobRun{}}, reasonSessionRefused, []string{"tempo"}, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t, namingChords("vocal"))
				w.nextJobs(archives(t), c.run)
				w.disarm()
				w.expectSessionArchived(t)
				expect(t, w.recording(t), conditionChordsSaved, conditions.False, c.reason, append(c.words, tracksUnharmed)...)
				w.nextJobs(namesChords(t))
				if w.wait(firstRetry); !c.again {
					expect(t, w.recording(t), conditionChordsSaved, conditions.False, c.reason)
					w.annotate(annotationRetryArchive, "true")
				}
				w.expectSessionArchived(t)
				expect(t, w.recording(t), conditionChordsSaved, conditions.True, reasonChordsSaved)
				if failure := w.recording(t).Status.Chords.Failure; failure != nil {
					t.Errorf("the status still has the failure %+v", failure)
				}
				if got := w.commands(); got != "archive name-chords name-chords" {
					t.Errorf("the Jobs ran %q", got)
				}
			})
		})
	}
}

// The archive wrote the takes into session.yaml. Whatever happens to the Song after that, naming
// the chords must not take them out.
func TestTheChordsKeepTheTakesInTheSummary(t *testing.T) {
	t.Parallel()
	songAt := namespace + "/" + songName
	cases := map[string]func(*world){
		"the Song is gone": func(w *world) { w.api.remove(songsKind, songAt) },
		"somebody deletes the layer": func(w *world) {
			w.api.edit(songsKind, songAt, func(o object) { o["spec"].(object)["layers"].([]any)[0].(object)["deleted"] = true })
		},
		"somebody throws the take away": func(w *world) {
			w.api.edit(songsKind, songAt, func(o object) { o["spec"].(object)["takes"] = []any{} })
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.put(songsKind, harbor())
				w.record(t, forSong, namingChords("vocal"))
				w.disarm()
				change(w)
				w.nextJobs(jobRun{chords: &jobRun{exitCode: exitRetry, message: "{}"}}, namesChords(t))
				w.cluster.finishJob(archiveKey, archives(t))
				w.wait(3 * time.Minute)
				expect(t, w.recording(t), conditionChordsSaved, conditions.True, reasonChordsSaved)
				w.api.mu.Lock()
				defer w.api.mu.Unlock()
				ran := w.cluster.ran
				if len(ran) != 3 || !strings.Contains(ran[0].session, "Harbor Lights") {
					t.Fatalf("the Jobs were %+v", ran)
				}
				for _, each := range ran[1:] {
					if each.session != ran[0].session {
						t.Errorf("a Job of the chords had the session file\n%s\nwant the one of the archive\n%s", each.session, ran[0].session)
					}
				}
			})
		})
	}
}

// Somebody can clean up the archive's Job, or its session file. Without a Song, the file can be
// made again as it was. With one, nobody knows which takes session.yaml has.
func TestTheSessionFileOfTheArchiveIsGone(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*world, string){
		"the Job":          func(w *world, _ string) { w.api.remove(jobsKind, archiveKey) },
		"the session file": func(w *world, file string) { w.api.remove(configMapsKind, file) },
	}
	for name, clean := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.put(songsKind, harbor())
				w.record(t, forSong, namingChords("vocal"))
				again := w.cleansUpBeforeTheChords(t, clean)
				w.expectSessionArchived(t)
				expect(t, w.recording(t), conditionChordsSaved, conditions.False, reasonSessionFileMissing, songName, "session.yaml", "marker", tracksUnharmed)
				if got := w.commands(); got != again {
					t.Errorf("the Jobs ran %q, want %q and nothing more", got, again)
				}
				// The archive writes the file again for a new marker, and then the chords have one.
				w.nextJobs(archives(t), namesChords(t))
				w.setMarkers("a good take")
				expect(t, w.recording(t), conditionChordsSaved, conditions.True, reasonChordsSaved)
			})
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t, namingChords("vocal"))
				w.cleansUpBeforeTheChords(t, clean)
				w.cluster.finishJob(chordsJobKey, namesChords(t))
				w.wait(second)
				expect(t, w.recording(t), conditionChordsSaved, conditions.True, reasonChordsSaved)
			})
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.put(songsKind, harbor())
				w.record(t, forSong, namingChords("vocal"))
				w.cleansUpBeforeTheChords(t, clean)
				w.delete()
				w.gone(t)
			})
		})
	}
}

// cleansUpBeforeTheChords archives the session, lets the first Job of the chords fail, and
// cleans up before the next one. It returns the commands that ran.
func (w *world) cleansUpBeforeTheChords(t *testing.T, clean func(*world, string)) string {
	t.Helper()
	w.nextJobs(archives(t), jobRun{chords: &jobRun{exitCode: exitRetry, message: "{}"}})
	w.disarm()
	expect(t, w.recording(t), conditionChordsSaved, conditions.False, reasonJobFailed)
	held := stored[job](t, w.api, jobsKind, archiveKey)
	clean(w, namespace+"/"+sessionFileOf(&held))
	w.wait(firstRetry + second)
	return "archive name-chords"
}

// The archive Job goes on without the tempo when a recorder refuses it. The Job of the chords
// must not try that again and again.
func TestAnOlderRecorderThatRefusesATempoAfterTheChords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session(namingChords("vocal"))
		j.plays(3)
		refuses := jobRun{exitCode: exitRefused, message: "reading /etc/recorder/session.json: unknown field `tempo`"}
		w.nextJobs(archives(t), refuses.after(`{"model":"own-1"}`))
		w.disarm()
		w.wait(time.Hour)
		w.expectSessionArchived(t)
		expect(t, w.recording(t), conditionChordsSaved, conditions.False, reasonSessionRefused, "tempo", tracksUnharmed)
		if got := w.commands(); got != "archive name-chords" {
			t.Errorf("the Jobs ran %q, want each once", got)
		}
	})
}

func (run jobRun) after(message string) jobRun {
	run.chords = &jobRun{message: message}
	return run
}

// One annotation is for everything of the session that failed.
func TestTheRetryAnnotationIsForTheSongAndTheChords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t, namingChords("vocal"))
		person := jobRun{chords: &jobRun{exitCode: exitPerson, message: `{"failed":[{"reason":"NameConflict","message":"a different file"}]}`}}
		w.nextJobs(archives(t), conflicts(t), person)
		w.disarm()
		expect(t, w.recording(t), conditionChordsSaved, conditions.False, "NameConflict")
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, "NameConflict")
		w.nextJobs(archivesBacking(t), namesChords(t))
		w.annotate(annotationRetryArchive, "true")
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonFilesVerified)
		expect(t, w.recording(t), conditionChordsSaved, conditions.True, reasonChordsSaved)
	})
}

// A Job that fails again after somebody asked waits for its time, or for the next annotation.
func TestARetryOfTheChordsThatFailsToo(t *testing.T) {
	t.Parallel()
	person := jobRun{chords: &jobRun{exitCode: exitPerson, message: `{"failed":[{"reason":"NameConflict","message":"a different file"}]}`}}
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t, namingChords("vocal"))
		w.nextJobs(archives(t), person, person, person)
		w.disarm()
		w.annotate(annotationRetryArchive, "true")
		w.wait(24 * time.Hour)
		if got := w.commands(); got != "archive name-chords name-chords" {
			t.Errorf("the Jobs ran %q, want one more for the annotation", got)
		}
		if _, asked := w.recording(t).Metadata.Annotations[annotationRetryArchive]; asked {
			t.Error("the annotation is still there")
		}
	})
}

// The API server can refuse the Job, such as for a quota.
func TestTheAPIServerRefusesTheJobOfTheChords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t, namingChords("vocal"))
		w.disarm()
		w.api.change(func(a *fakeAPI) { a.overQuota[jobsKind] = true })
		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(time.Hour)
		w.expectSessionArchived(t)
		expect(t, w.recording(t), conditionChordsSaved, conditions.False, reasonCreateRefused, "exceeded quota")

		tries := w.api.count("refuse jobs ")
		for range 20 {
			w.api.put(studiosKind, practiceRoom())
			w.wait(second)
		}
		if again := w.api.count("refuse jobs ") - tries; tries == 0 || again > 1 {
			t.Errorf("20 changes of the Studio caused %d tries after %d, want none before its time", again, tries)
		}
		w.nextJobs(namesChords(t))
		w.api.change(func(a *fakeAPI) { a.overQuota[jobsKind] = false })
		w.annotate(annotationRetryArchive, "true")
		expect(t, w.recording(t), conditionChordsSaved, conditions.True, reasonChordsSaved)
	})
}

// Two programs must not write session.yaml at the same time, and the markers are what a person
// waits for.
func TestMarkersThatChangeWhileTheChordsAreNamed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t, namingChords("vocal"))
		w.nextJobs(archives(t))
		w.disarm()
		w.api.change(func(*fakeAPI) { w.cluster.lingers[chordsJobKey] = true })
		w.setMarkers("a good take")
		w.wait(time.Minute)
		if got := w.commands(); got != "archive name-chords" {
			t.Fatalf("the Jobs ran %q while the pod of the chords existed, want no other", got)
		}
		w.nextJobs(archives(t), namesChords(t))
		w.api.remove(jobsKind, chordsJobKey)
		w.wait(second)
		if got := w.commands(); got != "archive name-chords archive name-chords" {
			t.Errorf("the Jobs ran %q, want the markers and then the chords", got)
		}
		expect(t, w.recording(t), conditionChordsSaved, conditions.True, reasonChordsSaved)

		w.nextJobs(archives(t))
		w.setMarkers("a better take")
		if got := w.commands(); got != "archive name-chords archive name-chords archive" {
			t.Errorf("the Jobs ran %q, want the markers alone after the chords were saved", got)
		}
	})
}

// A deleted Recording waits for a Job that works, because nobody can start another one later. It
// waits for nothing that failed or can't start: the audio is safe.
func TestADeletedRecordingAndItsChords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t, namingChords("vocal"))
		w.nextJobs(archives(t))
		w.delete()
		w.wait(3 * time.Hour)
		expect(t, w.recording(t), conditionChordsSaved, conditions.Unknown, reasonNamingChords)
		w.cluster.finishJob(chordsJobKey, namesChords(t))
		w.wait(second)
		w.gone(t)
	})
	for name, run := range map[string]jobRun{
		"it failed":              {chords: &jobRun{exitCode: exitRetry, message: "{}"}},
		"it failed for a person": {chords: &jobRun{exitCode: exitPerson, message: "{}"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t, namingChords("vocal"))
				w.nextJobs(archives(t), run)
				w.delete()
				w.gone(t)
			})
		})
	}
	t.Run("the Job gets no pod", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld(t)
			w.record(t, namingChords("vocal"))
			w.nextJobs(archives(t))
			w.disarm()
			w.api.remove(podsKind, chordsJobKey+"-2")
			w.wait(10 * time.Minute)
			w.expectSessionArchived(t)
			expect(t, w.recording(t), conditionChordsSaved, conditions.False, reasonCreateRefused, "tuesday-practice-name-chords has no pod")
			w.delete()
			w.gone(t)
		})
	})
	t.Run("somebody discards the audio while the Job hangs", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld(t)
			w.record(t, namingChords("vocal"))
			w.nextJobs(archives(t))
			w.disarm()
			w.api.edit(recordingsKind, recordingKey, func(o object) { meta(o)["annotations"] = object{annotationDiscardAudio: "true"} })
			w.delete()
			w.wait(time.Minute)
			w.gone(t)
		})
	})
	t.Run("its pod can't start", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld(t)
			w.record(t, namingChords("vocal"))
			w.delete()
			w.api.change(func(*fakeAPI) { w.cluster.unschedulable = "0/3 nodes are available: 3 Insufficient memory." })
			w.cluster.finishJob(archiveKey, archives(t))
			w.wait(second)
			w.gone(t)
		})
	})
}

// Nobody needs the outbox any more once the archive has the session.
func TestTheChordsNeedNoOutbox(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t, namingChords("vocal"))
		w.disarm()
		w.api.remove(volumesKind, outboxKey)
		w.nextJobs(namesChords(t))
		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(second)
		expect(t, w.recording(t), conditionChordsSaved, conditions.True, reasonChordsSaved)
	})
}

// The first container runs for minutes, and the other one waits all that time.
func TestALongSearchForChordsIsNoPodThatCantStart(t *testing.T) {
	t.Parallel()
	placed := object{"type": "PodScheduled", "status": "True", "lastTransitionTime": "2000-01-01T00:00:00Z"}
	pod := func(finder, archiver object) object {
		return object{"phase": "Pending", "conditions": []any{placed},
			"initContainerStatuses": []any{object{"name": chordsContainer, "state": finder}},
			"containerStatuses":     []any{object{"name": recorderContainer, "state": archiver}}}
	}
	waits := object{"waiting": object{"reason": "PodInitializing"}}
	for name, c := range map[string]struct {
		status object
		want   conditions.Status
		words  string
	}{
		"it looks for chords":         {pod(object{"running": object{}}, waits), conditions.Unknown, ""},
		"the other one starts now":    {pod(object{"terminated": object{"exitCode": 0}}, waits), conditions.Unknown, ""},
		"its image isn't there":       {pod(object{"waiting": object{"reason": "ImagePullBackOff", "message": "no such tag"}}, waits), conditions.False, "no such tag"},
		"the other image isn't there": {pod(object{"terminated": object{"exitCode": 0}}, object{"waiting": object{"reason": "ImagePullBackOff", "message": "no such recorder"}}), conditions.False, "no such recorder"},
		"a volume isn't there":        {pod(object{"waiting": object{"reason": "PodInitializing"}}, waits), conditions.False, "hasn't started"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t, namingChords("vocal"))
				w.nextJobs(archives(t))
				w.disarm()
				w.api.edit(podsKind, chordsJobKey+"-2", func(p object) { p["status"] = c.status })
				w.wait(10 * time.Minute)
				w.expectSessionArchived(t)
				reason := reasonNamingChords
				if c.want == conditions.False {
					reason = reasonContainerWaiting
				}
				expect(t, w.recording(t), conditionChordsSaved, c.want, reason, c.words)
			})
		})
	}
}

// People read these in the message: a model that can't be used, and a recorder that doesn't know
// the file.
func TestWhatTheConditionSaysAboutSavedChords(t *testing.T) {
	t.Parallel()
	odd := archives(t).after(`{"model":"own-1","modelFailure":"model.json: no such file"}`)
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t, namingChords("vocal"), func(r *recording.Recording) { r.Spec.Chords.Model.Image = chordsModelImage })
		w.nextJobs(archives(t), odd)
		w.disarm()
		expect(t, w.recording(t), conditionChordsSaved, conditions.True, reasonChordsSaved, "can't use the model of "+chordsModelImage, "model.json: no such file", "session.yaml doesn't list it")
	})
}

func TestTheJobOfTheChords(t *testing.T) {
	t.Parallel()
	r := tuesdayPractice(namingChords("vocal"), func(r *recording.Recording) {
		r.Spec.Chords.Model.Image = chordsModelImage
		r.Status.Snapshot = &recording.Snapshot{Chords: []recording.ChordInput{{Name: "vocal", Tracks: []string{"vocal"}}, {Name: "banjo"}}}
		r.Status.Archive.Directory = archivedAt
	})
	for _, archive := range []string{"recordings", outboxClaim} {
		r.Spec.Archive.ClaimName = archive
		spec := newChordsJob(&r, images{own: "operator", recorder: "recorder"}, "session").Spec
		pod := spec.Template.Spec
		finder := pod.InitContainers[0]
		var paths []string
		for _, mount := range finder.VolumeMounts {
			if !slices.ContainsFunc(pod.Volumes, func(v corev1.Volume) bool { return v.Name == mount.Name }) {
				t.Errorf("the pod has no volume %s", mount.Name)
			}
			paths = append(paths, mount.MountPath)
		}
		for _, mount := range pod.Containers[0].VolumeMounts {
			if mount.MountPath == outboxPath && archive != outboxClaim {
				t.Error("the Job has the outbox")
			}
		}
		if slices.ContainsFunc(pod.Volumes, func(v corev1.Volume) bool {
			return v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName == outboxClaim && archive != outboxClaim
		}) {
			t.Error("the pod mounts the outbox")
		}
		if !slices.Equal(paths, []string{archivePath, modelPath}) || finder.Image != "recorder" || pod.Containers[0].Image != "recorder" || pod.Containers[0].Args[0] != commandArchive {
			t.Errorf("the containers are %+v and %+v", finder, pod.Containers[0])
		}
		if finder.Resources.Limits.Memory().IsZero() || pod.PriorityClassName != soundPriority || pod.RestartPolicy != corev1.RestartPolicyNever {
			t.Errorf("the pod has the priority %q and the resources %+v", pod.PriorityClassName, finder.Resources)
		}
		if strings.Contains(strings.Join(finder.Args, " "), "banjo") {
			t.Errorf("the arguments are %q, want no input without a track", finder.Args)
		}
		var fails []int32
		for _, rule := range spec.PodFailurePolicy.Rules {
			if rule.Action == batchv1.PodFailurePolicyActionFailJob && *rule.OnExitCodes.ContainerName == chordsContainer {
				fails = rule.OnExitCodes.Values
			}
		}
		if !slices.Equal(fails, []int32{exitRefused, exitPerson}) {
			t.Errorf("the Job fails at once for %v of the first container", fails)
		}
	}
}

// A key press takes over what the Recorder says about chords, so that the Recording alone says
// what will be saved.
func TestANewRecordingHasTheChordsOfItsRecorder(t *testing.T) {
	t.Parallel()
	r := practice(func(r *recording.Recorder) {
		r.Spec.Chords = &recording.Chords{Inputs: []string{"vocal"}, Model: recording.ChordsModel{Image: chordsModelImage}}
	})
	if got := r.NewRecording("evening").Spec.Chords; got == nil || !slices.Equal(got.Inputs, []string{"vocal"}) || got.Model.Image != chordsModelImage {
		t.Errorf("the Recording has %+v", got)
	}
	r.Spec.Chords = &recording.Chords{}
	if got := r.NewRecording("evening").Spec.Chords; got != nil {
		t.Errorf("the Recording has %+v, want none without inputs", got)
	}
}
