package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	backingKey        = recordingKey + "-play-along"
	backingArchiveKey = recordingKey + "-play-along-archive"
	backingDiscardKey = recordingKey + "-play-along-discard"
	backingDirectory  = "practice-room/2026-12-21-1915/play-along"

	// The claim of the splitter for the Sink, which the song's pod shares.
	sinkClaim    = "practice-splitter-1a2b3c4d"
	sinkClaimKey = namespace + "/" + sinkClaim
)

func withBacking(r *recording.Recording) {
	r.Spec.PlayAlong = &recording.BackingOf{Recorder: recorderName}
}

// offerBacking creates the Recorder with what its splitter offers, and the claim
// of the splitter. It has no splitter pod, because these tests are about the
// session.
func (w *world) offerBacking(changes ...func(*recording.Recorder)) {
	w.api.change(func(*fakeAPI) { w.cluster.ports[sinkSelector] = true })
	w.api.put(claimsKind, object{"metadata": object{"name": sinkClaim, "namespace": namespace, "labels": object{labelManagedBy: componentName}}, "spec": object{"devices": object{"requests": []any{
		object{"name": sinkRequest, "exactly": object{"selectors": []any{object{"cel": object{"expression": sinkSelector}}}}},
	}}}})
	w.api.put(recordersKind, practice(append([]func(*recording.Recorder){playingAlong, func(r *recording.Recorder) {
		r.Spec.PlayAlong.Without = []string{"vocals"}
		r.Status.PlayAlong = &recording.PlayAlongStatus{Image: backingModel, Model: "htdemucs_6s", Node: recording.PlayAlongNode, ResourceClaimName: sinkClaim,
			Parts: []recording.PlayAlongPart{{Name: "vocals", Key: "v"}, {Name: "guitar", Key: "g"}}}
	}}, changes...)...))
}

// recordBacking lets a session and its song capture audio.
func (w *world) recordBacking(t *testing.T, changes ...func(*recording.Recording)) {
	t.Helper()
	w.offerBacking()
	w.record(t, append([]func(*recording.Recording){withBacking}, changes...)...)
	w.backingSays(lineCapturing)
}

func (w *world) backingSays(line int) {
	w.recorders.change(func() { w.recorders.backing = w.recorders.lines[line] })
	w.wait(second)
}

// backingPodIs sets the status that the kubelet gives the song's pod.
func (w *world) backingPodIs(status object) {
	w.api.edit(podsKind, backingKey, func(p object) { p["status"] = status })
	w.wait(second)
}

// expectSessionArchived checks that a session ended as one without a song.
func (w *world) expectSessionArchived(t *testing.T) {
	t.Helper()
	r := w.recording(t)
	expect(t, r, conditionArchived, conditions.True, reasonFilesVerified, "4 tracks and session.yaml are in practice-room/2026-12-21-1915")
	expect(t, r, conditionCapturing, conditions.False, reasonDisarmed)
	expectPhase(t, r, recording.Finished)
	if failure := r.Status.Archive.Failure; failure != nil {
		t.Errorf("the session's archive has the failure %+v", failure)
	}
}

func TestASessionSavesItsBackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerBacking()
		w.arm(t, withBacking)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.Unknown, reasonSongPending)
		if w.api.exists(podsKind, backingKey) {
			t.Error("the song's pod exists before the session has audio")
		}

		w.say(lineCapturing)
		pod := stored[pod](t, w.api, podsKind, backingKey)
		if claim := *pod.Spec.ResourceClaims[0].ResourceClaimName; claim != sinkClaim || len(pod.Spec.ResourceClaims) != 1 {
			t.Errorf("the song's pod has the claims %+v, want the splitter's", pod.Spec.ResourceClaims)
		}
		if got, want := pod.Spec.Containers[0].Resources.Claims, pod.Spec.ResourceClaims[0].Name; len(got) != 1 || got[0].Name != want {
			t.Errorf("the container uses the claims %+v, want %s", got, want)
		}
		if grace := *pod.Spec.TerminationGracePeriodSeconds; grace != 10 {
			t.Errorf("the song's pod has %d seconds to end, want 10", grace)
		}
		if claim := pod.Spec.Volumes[1].PersistentVolumeClaim.ClaimName; claim != outboxClaim {
			t.Errorf("the song's pod writes to %s, want the session's outbox", claim)
		}
		w.backingSays(lineCapturing)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonSavingSong, "6 tracks")

		w.cluster.runs = []jobRun{archives(t), archivesBacking(t)}
		w.disarm()
		w.expectSessionArchived(t)
		r := w.recording(t)
		expect(t, r, conditionPlayAlongCaptured, conditions.True, reasonFilesVerified, "6 tracks", backingDirectory, "of silence in 3 gaps")
		if got := r.Status.PlayAlong.Archive.Directory; got != backingDirectory {
			t.Errorf("the song's directory is %q, want %q", got, backingDirectory)
		}
		if got := w.commands(); got != "archive archive" {
			t.Errorf("the Jobs ran %q, want one for the session and one for the song", got)
		}
		for _, key := range []string{recorderKey, backingKey} {
			if w.api.exists(podsKind, key) {
				t.Errorf("the pod %s still exists", key)
			}
		}
		if w.api.exists(claimsKind, claimKey) {
			t.Error("the claim of the interface still exists")
		}
	})
}

// The song's recorder always starts after the session, so one gap at the start is no
// loss.
func TestTheSilenceInTheFilesOfTheBackingTrack(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		gaps   int
		frames int64
		want   string
	}{
		{"none", 0, 0, "in the claim recordings"},
		{"only the start", 1, 60_432, "in the claim recordings. The song's recorder started 1.259s after the session, so the files begin with silence"},
		{"a loss too", 2, 84_432, "in the claim recordings. They have 1.759s of silence in 2 gaps, and the first one is from before the song's recorder started"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := tuesdayPractice(withBacking)
			r.Status.Snapshot = &recording.Snapshot{}
			got := backingTrack{}.archived(&r, &archiveReport{SampleRate: 48_000, Gaps: c.gaps, GapFrames: c.frames})
			if got.Status != conditions.True || !strings.HasSuffix(got.Message, c.want) {
				t.Errorf("the condition is %s with %q, want True with %q at the end", got.Status, got.Message, c.want)
			}
		})
	}
}

// None of this reaches the session: it saves its audio, and the archive gets
// it.
func TestNoFaultOfTheBackingTrackReachesTheSession(t *testing.T) {
	t.Parallel()
	waits := func(reason string, last object) object {
		return object{"phase": "Running", "podIP": "music.pod", "containerStatuses": []any{object{
			"name": recorderContainer, "state": object{"waiting": object{"reason": reason, "message": "back-off 10s"}}, "lastState": last,
		}}}
	}
	cases := []struct {
		name   string
		fault  func(*world)
		status conditions.Status
		reason string
	}{
		{"the scheduler can't place its pod", func(w *world) {
			w.backingPodIs(object{"phase": "Pending", "conditions": []any{object{"type": "PodScheduled", "status": "False", "message": "Insufficient cpu"}}})
			w.wait(placeLimit)
		}, conditions.False, reasonUnschedulable},
		{"its image is missing", func(w *world) { w.backingPodIs(waits("ErrImagePull", object{})) }, conditions.False, reasonContainerWaiting},
		{"it crashes in a loop", func(w *world) {
			w.backingPodIs(waits("CrashLoopBackOff", object{"terminated": object{"exitCode": 1, "message": "no session file"}}))
		}, conditions.False, reasonRecorderRestarting},
		{"it doesn't answer", func(w *world) {
			w.recorders.change(func() { w.recorders.backingDown = true })
			w.wait(time.Minute)
		}, conditions.Unknown, reasonRecorderUnreachable},
		{"the splitter's node never appears", func(w *world) { w.backingSays(lineConnecting) }, conditions.False, "Connecting"},
		{"the splitter's node disappears", func(w *world) { w.backingSays(lineSignalLost) }, conditions.False, "SignalLost"},
		{"the disk gets short", func(w *world) { w.backingSays(lineOutboxReserved) }, conditions.False, "OutboxReserved"},
		{"the kubelet ends its pod", func(w *world) {
			w.backingPodIs(object{"phase": "Failed", "reason": "Evicted", "message": "The node was low on resource: memory."})
		}, conditions.False, reasonRecorderEnded},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.recordBacking(t)
				before := w.recording(t)
				c.fault(w)
				r := w.recording(t)
				expect(t, r, conditionPlayAlongCaptured, c.status, c.reason)
				for _, kind := range []string{conditionCapturing, conditionContinuous, conditionArchived} {
					was, _ := conditions.Find(before.Status.Conditions, kind)
					if now, _ := conditions.Find(r.Status.Conditions, kind); now != was {
						t.Errorf("%s changed to %+v", kind, now)
					}
				}
				w.cluster.runs = []jobRun{archives(t)}
				w.disarm()
				w.expectSessionArchived(t)
			})
		})
	}
}

// The kubelet can be gone with the song's pod on it. Only the song waits for
// that pod.
func TestAPodOfTheBackingTrackThatHangsHoldsOnlyTheBackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.cluster.lingers[backingKey] = true
		w.cluster.runs = []jobRun{archives(t), archivesBacking(t)}
		w.disarm()
		w.expectSessionArchived(t)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, reasonRecorderStopping, recordingName+"-play-along")
		if w.api.exists(claimsKind, claimKey) {
			t.Error("the claim of the interface still exists")
		}

		w.addChoir()
		w.say(lineCapturing)
		expect(t, w.choir(t), conditionCapturing, conditions.True, reasonSavingAudio)

		w.api.remove(podsKind, backingKey)
		w.wait(second)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonFilesVerified)
	})
}

const encoreKey = namespace + "/encore"

// encore makes a second Recording in the namespace.
func encore(r *recording.Recording) { r.Metadata.Name, r.Metadata.UID = "encore", "the-next-uid" }

func (w *world) encore(t *testing.T) recording.Recording {
	t.Helper()
	return stored[recording.Recording](t, w.api, recordingsKind, encoreKey)
}

// Both songs come from one splitter, and several pods can use one claim.
func TestTheNextBackingTrackDoesntWaitForAPodThatHangs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.cluster.lingers[backingKey] = true
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.api.put(recordingsKind, tuesdayPractice(withBacking, encore))
		w.wait(second)
		w.wait(second)
		next := w.encore(t)
		expect(t, next, conditionCapturing, conditions.True, reasonSavingAudio)
		expect(t, next, conditionPlayAlongCaptured, conditions.True, reasonSavingSong)
		if !w.api.exists(podsKind, backingKey) {
			t.Error("the pod of the first song is gone, want both at once")
		}
	})
}

// The splitter's claim goes when somebody turns playing along off, or sends
// the song back on other channels. Kubernetes keeps it until no pod uses it,
// and the next splitter needs its Sink, so the song's pod has to let go of it.
func TestABackingTrackEndsWithTheSplittersClaim(t *testing.T) {
	t.Parallel()
	deleting := func(w *world) {
		w.api.edit(claimsKind, sinkClaimKey, func(c object) {
			meta(c)["finalizers"], meta(c)["deletionTimestamp"] = []any{"resource.kubernetes.io/delete-protection"}, "2026-12-22T00:15:00Z"
		})
	}
	cases := []struct {
		name           string
		before, during func(*world)
	}{
		{"it is gone before the session", func(w *world) { w.api.remove(claimsKind, sinkClaimKey) }, func(*world) {}},
		{"it is being deleted before the session", deleting, func(*world) {}},
		{"it is being deleted during the session", func(*world) {}, deleting},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.offerBacking()
				c.before(w)
				w.record(t, withBacking)
				w.backingSays(lineCapturing)
				c.during(w)
				w.wait(second)
				r := w.recording(t)
				expect(t, r, conditionPlayAlongCaptured, conditions.False, reasonSplitterNotReady, sinkClaim)
				expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio)
				if w.api.exists(podsKind, backingKey) {
					t.Error("the song's pod still uses the claim")
				}
			})
		})
	}
}

// A new splitter for the same channels has a claim of the same name.
func TestABackingTrackGoesOnWithTheNextClaimOfTheSplitter(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.api.remove(claimsKind, sinkClaimKey)
		w.wait(second)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, reasonSplitterNotReady)
		w.offerBacking()
		w.backingSays(lineCapturing)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonSavingSong)
	})
}

// With this access mode, the two pods could never run together, and the
// song's could keep the session's next one from starting.
func TestAnOutboxForOnePodIsTheSessions(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(volumesKind, object{"metadata": object{"name": outboxClaim, "namespace": namespace},
			"spec": object{"accessModes": []any{string(corev1.ReadWriteOncePod)}}})
		w.recordBacking(t)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, reasonOutboxNotShared, outboxClaim)
		if w.api.exists(podsKind, backingKey) {
			t.Error("the song has a pod")
		}
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.expectSessionArchived(t)
	})
}

// The tracks of the song fill the same disk, so the warning has to come
// earlier.
func TestTheFreeSpaceCountsTheBackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.saysFree(2 * time.Hour)
		if got := w.eventsOf(eventOutboxLow); len(got) != 1 || !strings.Contains(got[0], "room for 48 minutes of audio") {
			t.Errorf("the Events are %q, want one Warning with 48 minutes", got)
		}
	})
}

// A song that stopped to leave space to the session takes none.
func TestTheFreeSpaceLeavesOutABackingTrackThatStoppedForIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.backingSays(lineOutboxReserved)
		w.saysFree(2 * time.Hour)
		if got := w.eventsOf(eventOutboxLow); len(got) != 0 {
			t.Errorf("the Events are %q, want none with room for two hours", got)
		}
		w.backingSays(lineCapturing)
		w.saysFree(119 * time.Minute)
		if got := w.eventsOf(eventOutboxLow); len(got) != 1 {
			t.Errorf("the Events are %q, want one Warning after the song goes on", got)
		}
	})
}

func TestABackingTrackThatIsSavedWritesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		before := w.recording(t).Metadata.ResourceVersion
		w.wait(time.Hour)
		if after := w.recording(t).Metadata.ResourceVersion; after != before {
			t.Errorf("the Recording went from version %s to %s, want no write", before, after)
		}
		w.restart(t)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonSavingSong)
	})
}

// A quota can leave room for the session's pod alone.
func TestARefusedPodOfTheBackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerBacking()
		w.arm(t, withBacking)
		w.api.change(func(a *fakeAPI) { a.overQuota[podsKind] = true })
		w.say(lineCapturing)
		r := w.recording(t)
		expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio)
		expect(t, r, conditionPlayAlongCaptured, conditions.False, reasonCreateRefused, "Pod tuesday-practice-play-along", "exceeded quota")
		if got := r.Status.PlayAlong.Recorder; got != "" {
			t.Errorf("status.playAlong.recorder is %q, want none", got)
		}
		w.api.change(func(a *fakeAPI) { a.overQuota = map[string]bool{} })
		w.wait(maxRefusalDelay)
		w.backingSays(lineCapturing)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonSavingSong)
	})
}

// The kubelet starts no pod again that it ended, and the session goes on
// without a new one of its own.
func TestAPodOfTheBackingTrackThatTheKubeletEndedIsReplaced(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.wait(10 * time.Minute)
		w.backingPodIs(object{"phase": "Failed", "reason": "Evicted", "message": "The node was low on resource: memory."})
		w.wait(second)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonSavingSong)
		if got := w.api.count("create pods " + backingKey); got != 2 {
			t.Errorf("the operator created %d pods for the song, want 2", got)
		}
		if got := w.api.count("create pods " + recorderKey); got != 1 {
			t.Errorf("the operator created %d pods for the session, want 1", got)
		}
	})
}

func TestAForeignPodWithTheNameOfTheBackingTracksStays(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerBacking()
		w.api.put(podsKind, object{"metadata": object{"name": recordingName + "-play-along", "namespace": namespace}, "spec": object{}, "status": object{}})
		w.record(t, withBacking)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, reasonNameTaken, recordingName+"-play-along")
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.expectSessionArchived(t)
		if !w.api.exists(podsKind, backingKey) {
			t.Error("the operator deleted a pod that isn't its own")
		}
	})
}
