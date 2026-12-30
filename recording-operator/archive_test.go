package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	batchv1 "k8s.io/api/batch/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// The archive must not read files that the recorder still writes.
func TestTheArchiveWaitsUntilTheRecorderIsGone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.lingers[recorderKey] = true
		w.disarm()
		w.wait(time.Minute)
		r := w.recording(t)
		expect(t, r, conditionArchived, conditions.False, reasonRecorderStopping, recordingName+"-recorder", "node-1")
		expectPhase(t, r, recording.Archiving)
		if got := w.commands(); got != "" {
			t.Errorf("the Jobs ran %q while the recorder's pod existed, want none", got)
		}
		w.api.remove(podsKind, recorderKey)
		w.wait(second)
		if got := w.commands(); got != "archive" {
			t.Errorf("the Jobs ran %q, want archive", got)
		}
	})
}

// The operator writes the directory before the Job, so a new operator
// sends the next Job to the same place.
func TestTheDirectoryIsInTheStatusBeforeTheJobStarts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.disarm()
		if got := w.recording(t).Status.Archive.Directory; got != "practice-room/2026-12-21-1915" {
			t.Errorf("the directory is %q", got)
		}
		w.api.mu.Lock()
		defer w.api.mu.Unlock()
		job := slices.Index(w.api.requests, "create jobs "+archiveKey)
		if !slices.Contains(w.api.requests[:job], "status recordings "+recordingKey) {
			t.Error("no status write came before the Job")
		}
	})
}

func TestTheArchiveDirectory(t *testing.T) {
	t.Parallel()
	started := time.Date(2026, 12, 22, 0, 15, 2, 0, time.UTC)
	session := func(change func(*recording.Recording)) recording.Recording {
		return tuesdayPractice(func(r *recording.Recording) {
			r.Status = recording.Status{StartedAt: &started, Snapshot: &recording.Snapshot{TakenAt: started.Add(-time.Hour)}}
			change(r)
		})
	}
	other := func(namespace string) recording.Recording {
		return recording.Recording{Metadata: recording.Metadata{Name: "earlier", Namespace: namespace, UID: "other"},
			Status: recording.Status{Archive: recording.Archive{Directory: "practice-room/2026-12-21-1915"}}}
	}
	cases := []struct {
		name  string
		own   recording.Recording
		other recording.Recording
		want  string
	}{
		{"in its time zone", session(func(*recording.Recording) {}), recording.Recording{}, "practice-room/2026-12-21-1915"},
		{"in UTC by default", session(func(r *recording.Recording) { r.Spec.TimeZone = "" }), recording.Recording{}, "practice-room/2026-12-22-0015"},
		{"the start is unknown", session(func(r *recording.Recording) { r.Status.StartedAt = nil }), recording.Recording{}, "practice-room/2026-12-21-1815"},
		{"another Recording has it", session(func(*recording.Recording) {}), other(namespace), "practice-room/2026-12-21-1915-tuesday-practice"},
		{"a Recording of another namespace has it", session(func(*recording.Recording) {}), other("church"), "practice-room/2026-12-21-1915"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := (&cluster{recordings: []recording.Recording{c.other, c.own}}).directory(&c.own)
			if err != nil || got != c.want {
				t.Errorf("got %q and the error %v, want %q", got, err, c.want)
			}
		})
	}
}

func TestTheJobFollowsTheRecordersExitStatuses(t *testing.T) {
	t.Parallel()
	r := tuesdayPractice(func(r *recording.Recording) { r.Status.Snapshot = &recording.Snapshot{} })
	rules := newSessionJob(&r, testImage, "session", commandArchive).Spec.PodFailurePolicy.Rules
	actions := map[int32]batchv1.PodFailurePolicyAction{}
	for _, rule := range rules[1:] {
		for _, status := range rule.OnExitCodes.Values {
			actions[status] = rule.Action
		}
	}
	if actions[1] != batchv1.PodFailurePolicyActionCount || actions[2] != batchv1.PodFailurePolicyActionFailJob || actions[3] != batchv1.PodFailurePolicyActionFailJob {
		t.Errorf("the actions are %v, want Count for 1 and FailJob for 2 and 3", actions)
	}
	if rules[0].Action != batchv1.PodFailurePolicyActionIgnore {
		t.Errorf("the first rule has the action %s, want Ignore for a disrupted pod", rules[0].Action)
	}
}

func TestTheVolumesOfAJob(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, command, archive string
		volumes                []string
		// mounts has the volume of each path.
		mounts map[string]string
	}{
		{"an archive", commandArchive, "recordings", []string{"session", "outbox", "archive"}, map[string]string{outboxPath: "outbox", archivePath: "archive"}},
		{"an archive in the outbox claim", commandArchive, "recording-outbox", []string{"session", "outbox"}, map[string]string{outboxPath: "outbox", archivePath: "outbox"}},
		{"a discard", commandDiscard, "recordings", []string{"session", "outbox"}, map[string]string{outboxPath: "outbox"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := tuesdayPractice(func(r *recording.Recording) { r.Spec.Archive.ClaimName = c.archive })
			spec := newSessionJob(&r, testImage, "session", c.command).Spec.Template.Spec
			var volumes []string
			for _, volume := range spec.Volumes {
				volumes = append(volumes, volume.Name)
			}
			if !slices.Equal(volumes, c.volumes) {
				t.Errorf("the volumes are %v, want %v", volumes, c.volumes)
			}
			mounts := map[string]string{}
			for _, mount := range spec.Containers[0].VolumeMounts {
				mounts[mount.MountPath] = mount.Name
			}
			if mounts[outboxPath] != c.mounts[outboxPath] || mounts[archivePath] != c.mounts[archivePath] {
				t.Errorf("the mounts are %v, want %v", mounts, c.mounts)
			}
		})
	}
}

// A file server that is down for a day gets a Job each hour, and the
// session is archived when it returns.
func TestAFailedCopyIsRepeatedForAsLongAsItTakes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = slices.Repeat([]jobRun{failsToCopy()}, 30)
		w.disarm()
		r := w.recording(t)
		expect(t, r, conditionArchived, conditions.False, "CopyFailed", "Stale file handle", "The next Job starts at")
		w.wait(24 * time.Hour)
		r = w.recording(t)
		expect(t, r, conditionArchived, conditions.False, "CopyFailed")
		if got := r.Status.Archive.Failure.Attempts; got < 24 || got > 30 {
			t.Errorf("%d Jobs failed in 24 hours, want one each hour after the first few", got)
		}
		w.api.change(func(*fakeAPI) { w.cluster.runs = []jobRun{archives(t)} })
		w.wait(maxRetry)
		r = w.recording(t)
		expect(t, r, conditionArchived, conditions.True, reasonFilesVerified)
		if r.Status.Archive.Failure != nil {
			t.Errorf("the status still has the failure %+v", r.Status.Archive.Failure)
		}
	})
}

func TestTheRetryDelayGrowsToAnHour(t *testing.T) {
	t.Parallel()
	want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60}
	for index, minutes := range want {
		if got := retryDelay(index + 1); got != minutes*time.Minute {
			t.Errorf("after %d failures the delay is %v, want %v", index+1, got, minutes*time.Minute)
		}
	}
}

// The time of the next Job is in the status, so a new operator waits for
// it and doesn't start over.
func TestARestartKeepsTheRetryDelay(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = slices.Repeat([]jobRun{failsToCopy()}, 5)
		w.disarm()
		w.wait(10 * time.Minute)
		before := w.recording(t).Status.Archive.Failure
		w.restart(t)
		if got := w.recording(t).Status.Archive.Failure; got.Attempts != before.Attempts || !got.RetryAt.Equal(*before.RetryAt) {
			t.Errorf("the failure is %+v after the restart, want %+v", got, before)
		}
	})
}

// A name conflict doesn't go away by itself, so the next Job waits for the
// person who fixed it.
func TestANameConflictWaitsForAPerson(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = []jobRun{conflicts(t), archives(t)}
		w.disarm()
		w.wait(24 * time.Hour)
		expect(t, w.recording(t), conditionArchived, conditions.False, "NameConflict", "vocal.wav", annotationRetryArchive)
		if got := w.commands(); got != "archive" {
			t.Errorf("the Jobs ran %q, want one archive", got)
		}
		w.annotate(annotationRetryArchive, "")
		r := w.recording(t)
		expect(t, r, conditionArchived, conditions.True, reasonFilesVerified)
		if _, left := r.Metadata.Annotations[annotationRetryArchive]; left {
			t.Error("the annotation is still on the Recording")
		}
	})
}

// The annotation also ends the wait of a failure that the operator would
// repeat by itself.
func TestTheRetryAnnotationStartsTheNextJobNow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = []jobRun{failsToCopy(), archives(t)}
		w.disarm()
		w.annotate(annotationRetryArchive, "now")
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified)
	})
}

func TestHowAJobFails(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		run    jobRun
		reason string
		words  string
		person bool
	}{
		{"it refuses the session", jobRun{exitCode: exitRefused, message: "reading /etc/recorder/session.json: unknown field `mood`"}, reasonSessionRefused, "unknown field", true},
		{"it is killed", jobRun{exitCode: 137}, reasonJobFailed, "exit status 137", false},
		{"its pod is gone", jobRun{exitCode: exitPerson, lost: true}, reasonJobFailed, "no pod of it says why", false},
		{"its report isn't JSON", jobRun{exitCode: exitRetry, message: "out of memory"}, reasonJobFailed, "out of memory", false},
		{"it has both kinds of failure", jobRun{exitCode: exitRetry, message: `{"failed":[{"file":"a.wav","reason":"NameConflict","message":"a"},{"file":"b.wav","reason":"CopyFailed","message":"b"}]}`}, "CopyFailed", "In all, 2 files failed", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				w.cluster.runs = []jobRun{c.run}
				w.disarm()
				r := w.recording(t)
				expect(t, r, conditionArchived, conditions.False, c.reason, c.words)
				if waits := r.Status.Archive.Failure.RetryAt == nil; waits != c.person {
					t.Errorf("the next Job waits for a person: %v, want %v", waits, c.person)
				}
			})
		})
	}
}

func TestAJobThatCantBeScheduledSaysWhy(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.unschedulable = `persistentvolumeclaim "recordings" not found`
		w.disarm()
		expect(t, w.recording(t), conditionArchived, conditions.False, reasonUnschedulable, `"recordings" not found`)
	})
}

func TestAForeignJobStays(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) {
			a.reacted = func(string, string, string) {}
			a.add(jobsKind, object{"metadata": object{"name": recordingName + "-archive", "namespace": namespace}, "spec": object{}})
			a.reacted = w.cluster.react
		})
		w.record(t)
		w.disarm()
		expect(t, w.recording(t), conditionArchived, conditions.False, reasonNameTaken, recordingName+"-archive")
		if !w.api.exists(jobsKind, archiveKey) {
			t.Error("the operator deleted the Job")
		}
	})
}

func (w *world) setMarkers(labels ...string) {
	w.edit(func(r object) {
		markers := []any{}
		for _, label := range labels {
			markers = append(markers, object{"time": "2026-12-22T00:42:10Z", "label": label})
		}
		r["spec"].(object)["markers"] = markers
	})
}

func (w *world) archivedMarkers(t *testing.T) []string {
	t.Helper()
	var labels []string
	for _, marker := range w.session(t).Markers {
		labels = append(labels, marker.Label)
	}
	return labels
}

func TestMarkersThatChange(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		when func(*world, *testing.T)
		// jobs is what the Jobs ran in the end.
		jobs string
	}{
		{"during the session", func(w *world, t *testing.T) {
			w.setMarkers("second chorus")
			w.cluster.runs = []jobRun{archives(t)}
			w.disarm()
		}, "archive"},
		{"while the Job runs", func(w *world, t *testing.T) {
			w.disarm()
			w.setMarkers("second chorus")
			w.cluster.runs = []jobRun{archives(t)}
			w.cluster.finishJob(archiveKey, archives(t))
			w.wait(second)
		}, "archive archive"},
		{"after the session", func(w *world, t *testing.T) {
			w.cluster.runs = []jobRun{archives(t), archives(t)}
			w.disarm()
			w.setMarkers("second chorus")
		}, "archive archive"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.record(t)
				c.when(w, t)
				expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified)
				expectPhase(t, w.recording(t), recording.Finished)
				if got := w.commands(); got != c.jobs {
					t.Errorf("the Jobs ran %q, want %q", got, c.jobs)
				}
				if got := w.archivedMarkers(t); !slices.Equal(got, []string{"second chorus"}) {
					t.Errorf("the last Job wrote the markers %v, want the new one", got)
				}
			})
		})
	}
}

// `kubectl wait` on Archived after an edit must not return before the
// archive has the markers.
func TestAnArchiveWithOldMarkersIsNotArchived(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.setMarkers("second chorus")
		r := w.recording(t)
		expect(t, r, conditionArchived, conditions.False, reasonMarkersChanged, "session.yaml")
		expectPhase(t, r, recording.Archiving)
	})
}

// Each Job reads a ConfigMap of its own, and the old ones don't pile up.
func TestAnEndedJobLeavesNoConfigMap(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		w.cluster.runs = slices.Repeat([]jobRun{archives(t)}, 4)
		w.disarm()
		w.setMarkers("intro")
		w.setMarkers("intro", "second chorus")
		w.api.mu.Lock()
		defer w.api.mu.Unlock()
		// One is the recorder's, and one the last Job's.
		if got := len(w.api.objects[configMapsKind]); got != 2 {
			t.Errorf("there are %d ConfigMaps, want 2", got)
		}
	})
}

// A Recording that never armed has nothing to archive.
func TestARecordingThatNeverArmedIsFinished(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		no := false
		w.arm(t, func(r *recording.Recording) { r.Spec.Armed = &no })
		r := w.recording(t)
		expect(t, r, conditionArchived, conditions.True, reasonNothingRecorded)
		expectPhase(t, r, recording.Finished)
		if got := w.api.count("create "); got != 0 {
			t.Errorf("the operator created %d objects, want none", got)
		}
	})
}
