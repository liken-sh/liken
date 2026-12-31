package main

// What somebody plays into the channels of the one interface of a test. The tuner and the chord
// finder of the test hear it (fakepitches_test.go and fakechords_test.go).

import (
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

type fakeAudio struct {
	mu sync.Mutex
	// played has the sound of a channel, by its number, and since when it began.
	played map[int]*tone
	since  map[int]time.Time
	// struck has every chord that somebody played, the oldest first.
	struck []struckChord
	// tuner is what is wrong with the tuner. readers is how many read its state now, and
	// joined how many ever did.
	tuner           tunerTrouble
	readers, joined int
}

func newFakeAudio() *fakeAudio {
	return &fakeAudio{played: map[int]*tone{}, since: map[int]time.Time{}}
}

func (f *fakeAudio) change(act func(*fakeAudio)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	act(f)
}

// plays gives a channel a sound, or takes it away.
func (f *fakeAudio) plays(channel int, sound *tone) {
	f.change(func(f *fakeAudio) {
		now := time.Now()
		f.since[channel] = now
		for index, each := range f.struck {
			if each.channel == channel && each.to.IsZero() {
				f.struck[index].to = now
			}
		}
		if f.played[channel] = sound; sound == nil {
			delete(f.played, channel)
		} else if sound.chord != "" {
			f.struck = append(f.struck, struckChord{channel: channel, name: sound.chord, from: now})
		}
	})
}

// plays also lets the tuner hear the sound.
func (r *tunedRoom) plays(channel int, sound *tone) {
	r.audio.plays(channel, sound)
	wait(second / 2)
}

// tunerReaders returns how many readers the tuner has, and how many it ever had. It
// listens to the room only for a reader.
func (f *fakeAudio) tunerReaders() (open, asked int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readers, f.joined
}

// tunes gives the Recorder a tuner with this pitch of A4.
func tunes(reference int) func(*world) {
	return func(w *world) {
		w.api.edit(recordersKind, practiceKey, func(r object) {
			spec := r["spec"].(object)
			if spec["screen"] == nil {
				spec["screen"] = object{"resourceClaimTemplateName": screenTemplate, "darkAfter": "0s"}
			}
			spec["tuner"] = clone(recording.Tuner{ReferenceHertz: reference})
		})
	}
}

// tunedRoom is a room whose screen has a tuner. What somebody plays there is as sound
// leaves it before control starts.
type tunedRoom struct {
	*room
	audio *fakeAudio
}

func newTunedRoom(t *testing.T, sound func(*fakeAudio), changes ...func(*world)) *tunedRoom {
	t.Helper()
	audio := newFakeAudio()
	orNothing(sound)(audio)
	r := newRoom(t, append(append([]func(*world){tunes(440)}, changes...), func(w *world) { w.audio = audio })...)
	return &tunedRoom{r, audio}
}
