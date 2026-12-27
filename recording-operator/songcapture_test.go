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
	songKey        = recordingKey + "-play-along"
	songArchiveKey = recordingKey + "-play-along-archive"
	songDiscardKey = recordingKey + "-play-along-discard"
	songDirectory  = "practice-room/2026-12-21-1915/play-along"

	// The claim of the splitter for the Sink, which the song's pod shares.
	sinkClaim    = "practice-splitter-1a2b3c4d"
	sinkClaimKey = namespace + "/" + sinkClaim
)

func withSong(r *recording.Recording) { r.Spec.PlayAlong = &recording.SongOf{Recorder: recorderName} }

// offerSong creates the Recorder with what its splitter offers, and the claim
// of the splitter. It has no splitter pod, because these tests are about the
// session.
func (w *world) offerSong(changes ...func(*recording.Recorder)) {
	w.api.change(func(*fakeAPI) { w.cluster.ports[sinkSelector] = true })
	w.api.put(claimsKind, object{"metadata": object{"name": sinkClaim, "namespace": namespace, "labels": object{labelManagedBy: componentName}}, "spec": object{"devices": object{"requests": []any{
		object{"name": sinkRequest, "exactly": object{"selectors": []any{object{"cel": object{"expression": sinkSelector}}}}},
	}}}})
	w.api.put(recordersKind, practice(append([]func(*recording.Recorder){playingAlong, func(r *recording.Recorder) {
		r.Spec.PlayAlong.Without = []string{"vocals"}
		r.Status.PlayAlong = &recording.PlayAlongStatus{Image: songModel, Model: "htdemucs_6s", Node: recording.PlayAlongNode, ResourceClaimName: sinkClaim,
			Parts: []recording.PlayAlongPart{{Name: "vocals", Key: "v"}, {Name: "guitar", Key: "g"}}}
	}}, changes...)...))
}

// recordSong lets a session and its song capture audio.
func (w *world) recordSong(t *testing.T, changes ...func(*recording.Recording)) {
	t.Helper()
	w.offerSong()
	w.record(t, append([]func(*recording.Recording){withSong}, changes...)...)
	w.songSays(lineCapturing)
}

func (w *world) songSays(line int) {
	w.recorders.change(func() { w.recorders.song = w.recorders.lines[line] })
	w.wait(second)
}

// songPodIs sets the status that the kubelet gives the song's pod.
func (w *world) songPodIs(status object) {
	w.api.edit(podsKind, songKey, func(p object) { p["status"] = status })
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

func TestASessionSavesItsSong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerSong()
		w.arm(t, withSong)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.Unknown, reasonSongPending)
		if w.api.exists(podsKind, songKey) {
			t.Error("the song's pod exists before the session has audio")
		}

		w.say(lineCapturing)
		pod := stored[pod](t, w.api, podsKind, songKey)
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
		w.songSays(lineCapturing)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonSavingSong, "6 tracks")

		w.cluster.runs = []jobRun{archives(t), archivesSong(t)}
		w.disarm()
		w.expectSessionArchived(t)
		r := w.recording(t)
		expect(t, r, conditionPlayAlongCaptured, conditions.True, reasonFilesVerified, "6 tracks", songDirectory, "of silence in 3 gaps")
		if got := r.Status.PlayAlong.Archive.Directory; got != songDirectory {
			t.Errorf("the song's directory is %q, want %q", got, songDirectory)
		}
		if got := w.commands(); got != "archive archive" {
			t.Errorf("the Jobs ran %q, want one for the session and one for the song", got)
		}
		for _, key := range []string{recorderKey, songKey} {
			if w.api.exists(podsKind, key) {
				t.Errorf("the pod %s still exists", key)
			}
		}
		if w.api.exists(claimsKind, claimKey) {
			t.Error("the claim of the interface still exists")
		}
	})
}

// None of this reaches the session: it saves its audio, and the archive gets
// it.
func TestNoFaultOfTheSongReachesTheSession(t *testing.T) {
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
			w.songPodIs(object{"phase": "Pending", "conditions": []any{object{"type": "PodScheduled", "status": "False", "message": "Insufficient cpu"}}})
		}, conditions.False, reasonUnschedulable},
		{"its image is missing", func(w *world) { w.songPodIs(waits("ErrImagePull", object{})) }, conditions.False, reasonContainerWaiting},
		{"it crashes in a loop", func(w *world) {
			w.songPodIs(waits("CrashLoopBackOff", object{"terminated": object{"exitCode": 1, "message": "no session file"}}))
		}, conditions.False, reasonRecorderRestarting},
		{"it doesn't answer", func(w *world) {
			w.recorders.change(func() { w.recorders.songDown = true })
			w.wait(time.Minute)
		}, conditions.Unknown, reasonRecorderUnreachable},
		{"the splitter's node never appears", func(w *world) { w.songSays(lineConnecting) }, conditions.False, "Connecting"},
		{"the splitter's node disappears", func(w *world) { w.songSays(lineSignalLost) }, conditions.False, "SignalLost"},
		{"the disk gets short", func(w *world) { w.songSays(lineOutboxReserved) }, conditions.False, "OutboxReserved"},
		{"the kubelet ends its pod", func(w *world) {
			w.songPodIs(object{"phase": "Failed", "reason": "Evicted", "message": "The node was low on resource: memory."})
		}, conditions.False, reasonRecorderEnded},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.recordSong(t)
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
func TestAPodOfTheSongThatHangsHoldsOnlyTheSong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordSong(t)
		w.cluster.lingers[songKey] = true
		w.cluster.runs = []jobRun{archives(t), archivesSong(t)}
		w.disarm()
		w.expectSessionArchived(t)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, reasonRecorderStopping, recordingName+"-play-along")
		if w.api.exists(claimsKind, claimKey) {
			t.Error("the claim of the interface still exists")
		}

		w.addChoir()
		w.say(lineCapturing)
		expect(t, w.choir(t), conditionCapturing, conditions.True, reasonSavingAudio)

		w.api.remove(podsKind, songKey)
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
func TestTheNextSongDoesntWaitForAPodThatHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordSong(t)
		w.cluster.lingers[songKey] = true
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.api.put(recordingsKind, tuesdayPractice(withSong, encore))
		w.wait(second)
		w.wait(second)
		next := w.encore(t)
		expect(t, next, conditionCapturing, conditions.True, reasonSavingAudio)
		expect(t, next, conditionPlayAlongCaptured, conditions.True, reasonSavingSong)
		if !w.api.exists(podsKind, songKey) {
			t.Error("the pod of the first song is gone, want both at once")
		}
	})
}

// The splitter's claim goes when somebody turns playing along off, or sends
// the song back on other channels. Kubernetes keeps it until no pod uses it,
// and the next splitter needs its Sink, so the song's pod has to let go of it.
func TestASongEndsWithTheSplittersClaim(t *testing.T) {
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
				w.offerSong()
				c.before(w)
				w.record(t, withSong)
				w.songSays(lineCapturing)
				c.during(w)
				w.wait(second)
				r := w.recording(t)
				expect(t, r, conditionPlayAlongCaptured, conditions.False, reasonSplitterNotReady, sinkClaim)
				expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio)
				if w.api.exists(podsKind, songKey) {
					t.Error("the song's pod still uses the claim")
				}
			})
		})
	}
}

// A new splitter for the same channels has a claim of the same name.
func TestASongGoesOnWithTheNextClaimOfTheSplitter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordSong(t)
		w.api.remove(claimsKind, sinkClaimKey)
		w.wait(second)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, reasonSplitterNotReady)
		w.offerSong()
		w.songSays(lineCapturing)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonSavingSong)
	})
}

// With this access mode, the two pods could never run together, and the
// song's could keep the session's next one from starting.
func TestAnOutboxForOnePodIsTheSessions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(volumesKind, object{"metadata": object{"name": outboxClaim, "namespace": namespace},
			"spec": object{"accessModes": []any{string(corev1.ReadWriteOncePod)}}})
		w.recordSong(t)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, reasonOutboxNotShared, outboxClaim)
		if w.api.exists(podsKind, songKey) {
			t.Error("the song has a pod")
		}
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.expectSessionArchived(t)
	})
}

// The tracks of the song fill the same disk, so the warning has to come
// earlier.
func TestTheFreeSpaceCountsTheSong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordSong(t)
		w.saysFree(2 * time.Hour)
		if got := w.eventsOf(eventOutboxLow); len(got) != 1 || !strings.Contains(got[0], "room for 48 minutes of audio") {
			t.Errorf("the Events are %q, want one Warning with 48 minutes", got)
		}
	})
}

// A song that stopped to leave space to the session takes none.
func TestTheFreeSpaceLeavesOutASongThatStoppedForIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordSong(t)
		w.songSays(lineOutboxReserved)
		w.saysFree(2 * time.Hour)
		if got := w.eventsOf(eventOutboxLow); len(got) != 0 {
			t.Errorf("the Events are %q, want none with room for two hours", got)
		}
		w.songSays(lineCapturing)
		w.saysFree(119 * time.Minute)
		if got := w.eventsOf(eventOutboxLow); len(got) != 1 {
			t.Errorf("the Events are %q, want one Warning after the song goes on", got)
		}
	})
}

func TestASongThatIsSavedWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordSong(t)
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
func TestARefusedPodOfTheSong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerSong()
		w.arm(t, withSong)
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
		w.songSays(lineCapturing)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonSavingSong)
	})
}

// The kubelet starts no pod again that it ended, and the session goes on
// without a new one of its own.
func TestAPodOfTheSongThatTheKubeletEndedIsReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordSong(t)
		w.wait(10 * time.Minute)
		w.songPodIs(object{"phase": "Failed", "reason": "Evicted", "message": "The node was low on resource: memory."})
		w.wait(second)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonSavingSong)
		if got := w.api.count("create pods " + songKey); got != 2 {
			t.Errorf("the operator created %d pods for the song, want 2", got)
		}
		if got := w.api.count("create pods " + recorderKey); got != 1 {
			t.Errorf("the operator created %d pods for the session, want 1", got)
		}
	})
}

func TestAForeignPodWithTheNameOfTheSongsStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerSong()
		w.api.put(podsKind, object{"metadata": object{"name": recordingName + "-play-along", "namespace": namespace}, "spec": object{}, "status": object{}})
		w.record(t, withSong)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, reasonNameTaken, recordingName+"-play-along")
		w.cluster.runs = []jobRun{archives(t)}
		w.disarm()
		w.expectSessionArchived(t)
		if !w.api.exists(podsKind, songKey) {
			t.Error("the operator deleted a pod that isn't its own")
		}
	})
}
