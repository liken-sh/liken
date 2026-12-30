package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// archivesBacking returns a run that archived the song.
func archivesBacking(t *testing.T) jobRun {
	t.Helper()
	var report map[string]any
	if err := json.Unmarshal([]byte(archives(t).message), &report); err != nil {
		t.Fatalf("decoding the recorder's example: %v", err)
	}
	report["directory"] = backingDirectory
	report["archived"] = strings.Fields("song-left.wav song-right.wav vocals-left.wav vocals-right.wav guitar-left.wav guitar-right.wav session.yaml")
	message, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("encoding the report: %v", err)
	}
	return jobRun{message: string(message)}
}

func TestTheArchiveOfTheBackingTrackFails(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.cluster.runs = []jobRun{archives(t), conflicts(t)}
		w.disarm()
		w.wait(24 * time.Hour)
		w.expectSessionArchived(t)
		r := w.recording(t)
		expect(t, r, conditionPlayAlongCaptured, conditions.False, "NameConflict")
		if failure := r.Status.PlayAlong.Archive.Failure; failure == nil || failure.Attempts != 1 {
			t.Errorf("the song's failure is %+v, want one attempt", failure)
		}
		w.cluster.runs = []jobRun{archivesBacking(t)}
		w.annotate(annotationRetryArchive, "true")
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonFilesVerified)
		if got := w.commands(); got != "archive archive archive" {
			t.Errorf("the Jobs ran %q, want one for the session and two for the song", got)
		}
	})
}

// The two retries of a session count apart.
func TestTheArchiveOfTheBackingTrackIsRepeated(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.cluster.runs = []jobRun{archives(t), failsToCopy(), archivesBacking(t)}
		w.disarm()
		w.expectSessionArchived(t)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, "CopyFailed")
		w.wait(firstRetry)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.True, reasonFilesVerified)
	})
}

func TestABackingTrackWithoutAudioIsNothingToArchive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerBacking()
		w.record(t, withBacking)
		w.cluster.runs = []jobRun{archives(t), {message: strings.Replace(recordsNothing(t).message, "practice-room/2026-12-21-1915", backingDirectory, 1)}}
		w.disarm()
		w.expectSessionArchived(t)
		r := w.recording(t)
		expect(t, r, conditionPlayAlongCaptured, conditions.False, reasonNothingRecorded)
		if got := r.Status.PlayAlong.Archive.Directory; got != "" {
			t.Errorf("the song has the directory %q, want none", got)
		}
	})
}

// Another Recording can have the interface for as long as this one is armed.
func TestASessionThatNeverStartedHasNoBackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerBacking()
		w.record(t)
		w.api.put(recordingsKind, tuesdayPractice(withBacking, encore))
		w.wait(second)
		expect(t, w.encore(t), conditionPlayAlongCaptured, conditions.Unknown, reasonSongPending)
		w.api.edit(recordingsKind, encoreKey, func(r object) { r["spec"].(object)["armed"] = false })
		w.wait(second)
		expect(t, w.encore(t), conditionArchived, conditions.True, reasonNothingRecorded)
		expect(t, w.encore(t), conditionPlayAlongCaptured, conditions.False, reasonNothingRecorded)
	})
}

// Deleting a Recording keeps its audio, and that is so for the song too.
func TestADeletedRecordingArchivesItsBackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.recordBacking(t)
		w.cluster.runs = []jobRun{archives(t)}
		w.delete()
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified)
		expect(t, w.recording(t), conditionPlayAlongCaptured, conditions.False, reasonCopying, "moving the song to "+backingDirectory)
		w.cluster.finishJob(backingArchiveKey, archivesBacking(t))
		w.wait(second)
		w.gone(t)
	})
}

func TestADiscardDeletesTheBackingTrackToo(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		before  func(*testing.T, *world)
		deletes []string
	}{
		{"during the session", func(*testing.T, *world) {}, []string{recordingUID, recordingUID + "-play-along"}},
		{"after the song's archive failed", func(t *testing.T, w *world) {
			w.cluster.runs = []jobRun{archives(t), conflicts(t)}
			w.disarm()
		}, []string{recordingUID + "-play-along"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.recordBacking(t)
				c.before(t, w)
				w.cluster.runs = []jobRun{{}, {}}
				w.annotate(annotationDiscardAudio, "true")
				w.delete()
				w.gone(t)
				if got := w.discarded(t); !slices.Equal(got, c.deletes) {
					t.Errorf("the Jobs deleted %q, want %q", got, c.deletes)
				}
			})
		})
	}
}

// discarded returns the uid of the audio that each discard Job deleted.
func (w *world) discarded(t *testing.T) []string {
	t.Helper()
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	var uids []string
	for _, each := range w.cluster.ran {
		var file sessionFile
		if err := json.Unmarshal([]byte(each.session), &file); err != nil {
			t.Fatalf("decoding the session file: %v", err)
		}
		if each.command == commandDiscard {
			uids = append(uids, file.UID)
		}
	}
	return uids
}
