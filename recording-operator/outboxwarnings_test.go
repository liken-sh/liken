package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// fourTracks is how many bytes a second of tuesday-practice takes.
const fourTracks = 4 * 48000 * bytesPerSample

// saysFree sends a state whose outbox has room for more audio.
func (w *world) saysFree(room time.Duration) { w.saysOutbox(room, "") }

// saysOutbox also sends the recorder's warning about a slow disk.
func (w *world) saysOutbox(room time.Duration, slow string) {
	w.recorders.sayText(fmt.Sprintf(`{"capturing":true,"message":%q,"startedAt":"2026-12-22T00:15:02.12Z","frames":48128,"sampleRate":48000,"gaps":0,"gapFrames":0,"outboxFreeBytes":%d}`,
		slow, int64(room/time.Second)*fourTracks))
	w.wait(second)
}

func (w *world) eventsOf(reason string) (messages []string) {
	for _, event := range w.api.recorded.List() {
		if event.Reason == reason {
			messages = append(messages, event.Type+" "+event.Message)
		}
	}
	return messages
}

func TestASmallRestOfTheOutboxIsReported(t *testing.T) {
	t.Parallel()
	const words = "less than an hour"
	cases := []struct {
		name string
		room []time.Duration
		low  bool
	}{
		{"enough", []time.Duration{61 * time.Minute}, false},
		{"less than an hour", []time.Duration{2 * time.Hour, 59 * time.Minute}, true},
		{"a little more again", []time.Duration{59 * time.Minute, 61 * time.Minute}, true},
		{"enough again", []time.Duration{59 * time.Minute, 2 * time.Hour}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.arm(t)
				for _, room := range c.room {
					w.saysFree(room)
				}
				r := w.recording(t)
				if c.low {
					expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio, outboxClaim, words)
					return
				}
				if got, _ := conditions.Find(r.Status.Conditions, conditionCapturing); got.Status != conditions.True || got.Message != "The recorder saves 4 channels of the Source "+sourceName {
					t.Errorf("Capturing is %s with %q, want True without a warning", got.Status, got.Message)
				}
			})
		})
	}
}

// The free space changes each second, and the status and the Events must
// not follow it.
func TestTheFreeSpaceIsReportedOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		w.saysFree(59 * time.Minute)
		before := w.recording(t).Metadata.ResourceVersion
		for left := 58; left > 10; left-- {
			w.saysFree(time.Duration(left) * time.Minute)
		}
		if after := w.recording(t).Metadata.ResourceVersion; after != before {
			t.Errorf("the Recording went from version %s to %s while the outbox filled, want no write", before, after)
		}
		w.say(lineSignalLost)
		w.saysFree(9 * time.Minute)
		if got := w.eventsOf(eventOutboxLow); len(got) != 1 || got[0] != "Warning The outbox claim recording-outbox has 1.9 GiB free, which is room for 59 minutes of audio" {
			t.Errorf("the Events are %q, want one Warning with the space at that moment", got)
		}
		if r := w.recording(t); r.Status.Phase != recording.Capturing {
			t.Errorf("the phase is %s", r.Status.Phase)
		}
	})
}

// fallingBehind returns the recorder's own warning.
func fallingBehind(t *testing.T) string {
	t.Helper()
	lines := strings.Split(readTestdata(t, "state.jsonl"), "\n")
	var state recorderState
	if err := json.Unmarshal([]byte(lines[lineFallingBehind]), &state); err != nil || !state.Capturing || state.Message == "" {
		t.Fatalf("the recorder's example is %+v with the error %v, want a warning while it captures", state, err)
	}
	return state.Message
}

// laterWarning returns the warning with another number of seconds.
func laterWarning(t *testing.T, seconds string) string {
	return strings.Replace(fallingBehind(t), "8", seconds, 1)
}

func TestASlowOutboxIsReported(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		say  func(*world, string)
		// words are in the message of Capturing, and absent isn't unless it
		// is empty.
		words  []string
		absent string
	}{
		{"it falls behind", func(w *world, warning string) { w.saysOutbox(2*time.Hour, warning) }, []string{"falling behind"}, "less than an hour"},
		{"it is also nearly full", func(w *world, warning string) { w.saysOutbox(30*time.Minute, warning) }, []string{"falling behind", "less than an hour"}, ""},
		{"it has just caught up", func(w *world, warning string) {
			w.saysOutbox(2*time.Hour, warning)
			w.saysFree(2 * time.Hour)
		}, []string{"falling behind"}, "less than an hour"},
		{"it has kept up for a while", func(w *world, warning string) {
			w.saysOutbox(2*time.Hour, warning)
			w.saysFree(2 * time.Hour)
			w.wait(slowOver + 10*second)
		}, nil, "falling behind"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.arm(t)
				c.say(w, fallingBehind(t))
				r := w.recording(t)
				expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio, c.words...)
				if got, _ := conditions.Find(r.Status.Conditions, conditionCapturing); c.absent != "" && strings.Contains(got.Message, c.absent) {
					t.Errorf("the message is %q, want it without %q", got.Message, c.absent)
				}
			})
		})
	}
}

// The recorder's warning has a number that changes each second, and a disk
// near its limit can fall behind and catch up again and again.
func TestASlowOutboxIsReportedOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t)
		w.saysOutbox(2*time.Hour, fallingBehind(t))
		before := w.recording(t).Metadata.ResourceVersion
		for range 20 {
			w.saysOutbox(2*time.Hour, laterWarning(t, "7"))
			w.saysFree(2 * time.Hour)
			w.saysOutbox(2*time.Hour, laterWarning(t, "6"))
		}
		if after := w.recording(t).Metadata.ResourceVersion; after != before {
			t.Errorf("the Recording went from version %s to %s, want no write", before, after)
		}
		if got := w.eventsOf(eventOutboxSlow); len(got) != 1 || got[0] != "Warning "+fallingBehind(t) {
			t.Errorf("the Events are %q, want one Warning with the recorder's first message", got)
		}
	})
}
