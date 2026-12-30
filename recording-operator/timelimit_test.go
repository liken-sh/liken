package main

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

func limitedTo(limit string) func(*recording.Recording) {
	return func(r *recording.Recording) { r.Spec.MaxDuration = limit }
}

// recordFrom arms a Recording with a limit, and lets its first sample
// arrive at some distance from the operator's present.
func (w *world) recordFrom(t *testing.T, limit string, offset time.Duration) {
	t.Helper()
	w.arm(t, limitedTo(limit))
	w.saysAudio(time.Now().Add(offset), second)
}

// archivesNext lets the next Job archive what the recorder saved. It takes
// the lock, because the Job starts at the limit and not at an act of the
// test.
func (w *world) archivesNext(t *testing.T) {
	t.Helper()
	run := archivesSince(*w.recording(t).Status.StartedAt)
	w.api.change(func(*fakeAPI) { w.cluster.runs = []jobRun{run} })
}

// The limit ends a session that nobody stopped, in the same way as a
// person would: the recorder finishes, and the files are archived.
func TestASessionEndsAtItsTimeLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordFrom(t, "12h", 0)
		w.archivesNext(t)
		w.wait(12*time.Hour - 10*second)
		if !w.api.exists(podsKind, recorderKey) {
			t.Fatal("the recorder's pod is gone before the limit")
		}
		w.wait(20 * second)
		r := w.recording(t)
		expect(t, r, conditionCapturing, conditions.False, reasonTimeLimitReached, "12h")
		expect(t, r, conditionArchived, conditions.True, reasonFilesVerified)
		expectPhase(t, r, recording.Finished)
		if w.api.exists(podsKind, recorderKey) || r.Status.EndedAt == nil {
			t.Errorf("the recorder's pod remains, or endedAt is missing in %+v", r.Status)
		}
		if !*r.Spec.Armed {
			t.Error("the operator changed spec.armed")
		}
		if got := w.eventsOf(reasonTimeLimitReached); len(got) != 1 {
			t.Errorf("the Events are %q, want one", got)
		}
	})
}

// The limit can have passed when the operator first hears of the audio.
func TestALimitThatHasPassedEndsTheSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t, limitedTo("2s"))
		w.wait(10 * second)
		w.saysAudio(time.Now().Add(-5*second), 5*second)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonTimeLimitReached)
	})
}

// The watch can be behind although it looks healthy, and a person who raised
// the limit in time expects the session to go on.
func TestALimitThatWasRaisedUnseenDoesntEndTheSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordFrom(t, "2h", 0)
		w.wait(time.Hour)
		w.api.freeze(true)
		w.edit(func(r object) { r["spec"].(object)["maxDuration"] = "4h" })
		w.wait(90 * time.Minute)
		if r := w.recording(t); r.Status.EndedAt != nil || !w.api.exists(podsKind, recorderKey) {
			t.Fatalf("the session ended at its old limit: %+v", r.Status.Conditions)
		}
		w.wait(2 * time.Hour)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonTimeLimitReached, "4h")
	})
}

// Audio that nobody wanted can be deleted, and a session that ended too
// early can't be repeated. So a doubt keeps the recorder.
func TestASessionGoesOnWhileItsLimitCantBeChecked(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordFrom(t, "2h", 0)
		w.api.change(func(a *fakeAPI) { a.unreadable = true })
		w.wait(3 * time.Hour)
		if r := w.recording(t); r.Status.EndedAt != nil || !w.api.exists(podsKind, recorderKey) {
			t.Fatalf("the session ended although its Recording can't be read: %+v", r.Status.Conditions)
		}
		w.api.change(func(a *fakeAPI) { a.unreadable = false })
		w.wait(5 * time.Minute)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonTimeLimitReached)
	})
}

// No later change may start the session again, because its files are on
// their way to the archive.
func TestASessionThatReachedItsLimitStaysEnded(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(*testing.T, *world)
	}{
		{"the operator restarts", func(t *testing.T, w *world) { w.restart(t) }},
		{"the limit is raised", func(_ *testing.T, w *world) {
			w.edit(func(r object) { r["spec"].(object)["maxDuration"] = "24h" })
		}},
		{"the limit is removed", func(_ *testing.T, w *world) {
			w.edit(func(r object) { delete(r["spec"].(object), "maxDuration") })
		}},
		{"a person disarms it too", func(_ *testing.T, w *world) { w.disarm() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.recordFrom(t, "1h", 0)
				w.archivesNext(t)
				w.wait(2 * time.Hour)
				c.act(t, w)
				w.wait(time.Hour)
				expect(t, w.recording(t), conditionCapturing, conditions.False, reasonTimeLimitReached)
				if w.api.exists(podsKind, recorderKey) {
					t.Error("the session has a recorder again")
				}
			})
		})
	}
}

// The deadline comes from the status, so an operator that was away does
// what the one before it would have done.
func TestARestartedOperatorKeepsTheLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordFrom(t, "2h", 0)
		w.stop()
		time.Sleep(time.Hour)
		w.run(t)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
		w.wait(time.Hour + second)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonTimeLimitReached)
	})
}

// A session can't be repeated, so nothing but a limit that has passed may
// end one.
func TestWhatNeverEndsASession(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, limit string
		// offset is how far the clock of the recorder's machine is from
		// the operator's.
		offset time.Duration
	}{
		{"no limit", "", 0},
		{"a limit of zero", "0s", 0},
		{"a negative limit", "-1h", 0},
		{"a limit without a unit", "12", 0},
		{"a limit that isn't a duration", "soon", 0},
		{"a limit that is too long for a duration", "99999999h", 0},
		{"a recorder whose clock is years behind", "36h", -30 * 365 * 24 * time.Hour},
		{"a recorder whose clock is ahead", "36h", 48 * time.Hour},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.recordFrom(t, c.limit, c.offset)
				w.wait(24 * time.Hour)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
			})
		})
	}
}

// The time before the first sample doesn't count.
func TestASessionWithoutAudioHasNoDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t, limitedTo("1h"))
		w.wait(24 * time.Hour)
		expect(t, w.recording(t), conditionCapturing, conditions.False, "Connecting")
	})
}

// A person who notices the limit in time can still move it.
func TestTheLimitCanChangeDuringTheSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordFrom(t, "2h", 0)
		w.edit(func(r object) { r["spec"].(object)["maxDuration"] = "4h" })
		w.wait(3 * time.Hour)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
		w.wait(time.Hour + second)
		expect(t, w.recording(t), conditionCapturing, conditions.False, reasonTimeLimitReached)
	})
}

// The screen's program reads the recorder at this address, so it can't
// outlive the pod.
func TestTheStatusHasTheRecordersAddress(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		if got, want := w.recording(t).Status.RecorderAddress, addressOf(recorderKey)+":8080"; got != want {
			t.Errorf("the address is %q, want %q", got, want)
		}
		w.cluster.lingers[recorderKey] = true
		w.disarm()
		if w.recording(t).Status.RecorderAddress == "" {
			t.Error("the address is gone while the recorder finishes")
		}
		w.api.remove(podsKind, recorderKey)
		w.wait(second)
		if got := w.recording(t).Status.RecorderAddress; got != "" {
			t.Errorf("the address is %q after the pod is gone, want none", got)
		}
	})
}

func TestARecordersAddress(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, phase, address, want string }{
		{"IPv4", "Running", "10.0.0.1", "10.0.0.1:8080"},
		{"IPv6", "Running", "fd00::1", "[fd00::1]:8080"},
		{"not started", "Pending", "10.0.0.1", ""},
		{"evicted", "Failed", "10.0.0.1", ""},
		{"no address yet", "Running", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := convert[pod](t, object{"status": object{"phase": c.phase, "podIP": c.address}})
			if got := recorderAddress(&p); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}
