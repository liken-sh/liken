package main

import (
	"encoding/json"
	"math"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// jamDelay is the time from a note of the drums to its sound, in the player's
	// example. It is 19 ms.
	jamDelay = 912

	// jamBar is the frame of the files with the first bar of the clock.
	jamBar = 72000
)

// Each note of the drums leaves on a beat of the clock, and the files have its sound
// 19 ms later. Everybody in the room played to that sound, so the click of the song
// has to meet it. Without an answer about that, the bars are where the notes are.
func TestTheClickOfAJamMeetsTheSoundOfItsDrums(t *testing.T) {
	t.Parallel()
	example := strings.Join(linesOf(t, "play-sounds.json"), "")
	cases := []struct {
		name string
		pods recording.PodNotes
		// said is the answer of the player.
		said string
		// asked is what control wants to know besides the session.
		asked url.Values
		delay int64
	}{
		{"the notes are in the archive", savedNotes("practice-room/2026-12-21-1915/pods"), example,
			url.Values{"pods": {recordingUID + "-pods"}, "podsDirectory": {"practice-room/2026-12-21-1915/pods"}}, jamDelay},
		{"the notes are still in the outbox", savedNotes(""), example, url.Values{"pods": {recordingUID + "-pods"}}, jamDelay},
		{"a player that doesn't know it", savedNotes(""), strings.Replace(example, `,"delay":912`, "", 1), url.Values{"pods": {recordingUID + "-pods"}}, 0},
		{"no Sequencer", recording.PodNotes{}, strings.Replace(example, `,"delay":912`, "", 1), url.Values{}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newOldRoom(t, func(w *world) {
					w.api.edit(recordingsKind, recordingKey, func(o object) { jamInArchive(t, o, c.pods) })
					w.recorders.player.sounds[recordingUID] = c.said
				})
				r.key("enter", "down", "enter")
				r.goOn(second)
				r.key("m")
				r.goOn(second)

				c.asked.Set("recording", recordingUID)
				c.asked.Set("directory", sessionDirectory)
				if got := r.recorders.player.asked; len(got) != 1 || got[0] != c.asked.Encode() {
					t.Errorf("the player was asked %q, want %q", got, c.asked.Encode())
				}
				songs := r.songs(t)
				if len(songs) != 1 || len(songs[0].Spec.Takes) != 2 {
					t.Fatalf("the songs are %+v, want one with two takes", songs)
				}
				bars, has := songs[0].Bars()
				if !has {
					t.Fatalf("the song is %+v, want its bars", songs[0].Spec)
				}
				for _, take := range songs[0].Spec.Takes {
					sound := jamBar + 8*songRate/2 + c.delay - take.From + take.At
					if click := bars.Beat(int64(math.Round(float64(sound) / (songRate / 2)))); click != sound {
						t.Errorf("in the take %s, the drums sound %.1f ms after the click at %d, want them together", take.ID, float64(sound-click)*1000/songRate, click)
					}
				}
			})
		})
	}
}

// A slow archive can cost the bars of one opening. The next one asks again.
func TestAnUnfinishedAnswerIsForOneOpening(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newOldRoom(t, func(w *world) {
			w.api.edit(recordingsKind, recordingKey, func(o object) { jamInArchive(t, o, savedNotes("practice-room/2026-12-21-1915/pods")) })
			w.recorders.player.sounds[recordingUID] = strings.Join(linesOf(t, "play-sounds-unfinished.json"), "")
		})
		asked := func(want int) {
			t.Helper()
			if got := len(r.recorders.player.asked); got != want {
				t.Fatalf("the player was asked %d times, want %d", got, want)
			}
		}
		r.key("enter", "down", "enter")
		r.goOn(10 * time.Minute)
		asked(1)
		if rows := r.picture(t).Page.Rows; len(rows) != 4 {
			t.Errorf("the page has the rows %+v, want the click, two layers, and a new one", rows)
		}
		r.key("esc")
		r.recorders.player.change(func() {
			r.recorders.player.sounds[recordingUID] = strings.Join(linesOf(t, "play-sounds.json"), "")
		})
		for range 2 {
			r.key("enter", "down", "enter")
			r.goOn(second)
			// A whole answer is kept.
			asked(2)
			r.key("esc")
			r.goOn(second)
		}
		r.key("enter", "down", "enter", "m")
		r.goOn(second)
		song := r.songs(t)[0]
		bars, _ := song.Bars()
		take := song.Spec.Takes[0]
		if sound := jamBar + jamDelay + 8*songRate/2 - take.From + take.At; bars.Beat(int64(math.Round(float64(sound)/(songRate/2)))) != sound {
			t.Errorf("the drums sound at %d, which is on no beat of %+v", sound, bars)
		}
	})
}

// The best delay so far is better than none, and the next opening can have the right
// one.
func TestAnUnfinishedDelayIsUsedAndAskedForAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		whole := strings.Join(linesOf(t, "play-sounds.json"), "")
		r := newOldRoom(t, func(w *world) {
			w.api.edit(recordingsKind, recordingKey, func(o object) { jamInArchive(t, o, savedNotes("practice-room/2026-12-21-1915/pods")) })
			w.recorders.player.sounds[recordingUID] = strings.Replace(whole, `"delay":912`, `"delay":1296,"delayUnfinished":true`, 1)
		})
		r.key("enter", "down", "enter")
		r.goOn(second)
		r.key("esc")
		r.goOn(second)
		if got := len(r.recorders.player.asked); got != 1 {
			t.Fatalf("the player was asked %d times, want 1", got)
		}
		r.key("enter", "down", "enter", "m")
		r.goOn(second)
		if got := len(r.recorders.player.asked); got != 2 {
			t.Errorf("the player was asked %d times, want 2", got)
		}
		song := r.songs(t)[0]
		bars, _ := song.Bars()
		take := song.Spec.Takes[0]
		if sound := jamBar + 1296 + 8*songRate/2 - take.From + take.At; bars.Beat(int64(math.Round(float64(sound)/(songRate/2)))) != sound {
			t.Errorf("a sound with the delay so far is at %d, which is on no beat of %+v", sound, bars)
		}
	})
}

// savedNotes says that a session has the notes of its drums, in a directory of the
// archive or still in the outbox.
func savedNotes(directory string) recording.PodNotes {
	notes := recording.PodNotes{Sequencers: []string{"drums"}}
	notes.StartedAt, notes.Archive.Directory = &sessionStart, directory
	return notes
}

// jamInArchive makes a jam of a session in the archive, with the tracks of the player's
// example.
func jamInArchive(t *testing.T, o object, pods recording.PodNotes) {
	t.Helper()
	held := oldEvening()
	held.Spec.Clock = &recording.ClockOf{Recorder: "desk"}
	held.Status.SampleRate, held.Status.Frames = songRate, 14400000
	held.Status.Snapshot.Tracks = []recording.Track{{Number: 9, Name: "guitar"}, {Number: 11, Name: "vocals"}}
	held.Status.Snapshot.Channels = []recording.Channel{{Number: 9, Name: "guitar"}, {Number: 11, Name: "vocals"}}
	held.Status.Tempo = []recording.TempoChange{{Frame: jamBar, Tempo: meter(120, 4, 4), StartAt: firstStart, Bar: 1, Beat: 1}}
	held.Status.Pods = pods
	body, err := json.Marshal(held)
	if err != nil {
		t.Fatal(err)
	}
	next := object{}
	if err := json.Unmarshal(body, &next); err != nil {
		t.Fatal(err)
	}
	o["spec"], o["status"] = next["spec"], next["status"]
}
