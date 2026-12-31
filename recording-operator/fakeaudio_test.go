package main

// What somebody plays into the channels of the one interface of a test, and the audio-api that
// streams it to a chord finder, as an endless WAVE file in real time. The tuner of the test hears
// the same room (fakepitches_test.go).

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/recording-operator/recording"
)

type fakeAudio struct {
	server    *apiservertest.Server
	directory string

	mu sync.Mutex
	// played has the sound of a channel, by its number, and since when it began.
	played map[int]*tone
	since  map[int]time.Time
	// tuner is what is wrong with the tuner. readers is how many read its state now, and
	// joined how many ever did.
	tuner           tunerTrouble
	readers, joined int
	// width is how many channels the interface has.
	width  int
	refuse int
	told   problem
	// garbled sends something that isn't WAVE, silent sends no samples,
	// floods sends them as fast as it can, and cut ends each stream.
	garbled, silent, floods, cut bool

	// late is how long the answer takes.
	late time.Duration

	open   int
	asked  []time.Time
	paths  []string
	tokens []string
}

func newFakeAudio(t *testing.T) *fakeAudio {
	t.Helper()
	f := &fakeAudio{directory: t.TempDir(), played: map[int]*tone{}, since: map[int]time.Time{}, width: 12}
	f.write(t, audioTokenFile, "first\n")
	f.write(t, audioAuthorityFile, string(podcertificatestest.NewCA(t, podcertificates.ECDSAP384).Trust()))
	f.server = apiservertest.Start(t, f)
	return f
}

func (f *fakeAudio) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.directory, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeAudio) remove(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(f.directory, name)); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeAudio) access() audioAccess {
	return audioAccess{transport: f.server, directory: f.directory}
}

func (f *fakeAudio) change(act func(*fakeAudio)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	act(f)
}

// plays gives a channel a sound, or takes it away.
func (f *fakeAudio) plays(channel int, sound *tone) {
	f.change(func(f *fakeAudio) {
		f.since[channel] = time.Now()
		if f.played[channel] = sound; sound == nil {
			delete(f.played, channel)
		}
	})
}

// plays also lets the tuner hear the sound.
func (r *tunedRoom) plays(channel int, sound *tone) {
	r.audio.plays(channel, sound)
	wait(second / 2)
}

// streams returns how many streams of audio-api are open, and how many requests
// there were.
func (f *fakeAudio) streams() (open, asked int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.open, len(f.asked)
}

// tunerReaders returns how many readers the tuner has, and how many it ever had. It
// listens to the room only for a reader.
func (f *fakeAudio) tunerReaders() (open, asked int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readers, f.joined
}

func (f *fakeAudio) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.asked, f.paths, f.tokens = append(f.asked, time.Now()), append(f.paths, r.URL.RequestURI()), append(f.tokens, r.Header.Get("Authorization"))
	refuse, told, garbled, late := f.refuse, f.told, f.garbled, f.late
	f.open++
	f.mu.Unlock()
	defer f.change(func(f *fakeAudio) { f.open-- })
	select {
	case <-time.After(late):
	case <-r.Context().Done():
		return
	}
	if refuse != 0 {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(refuse)
		_ = json.NewEncoder(w).Encode(told)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	if garbled {
		_, _ = w.Write([]byte("<!DOCTYPE html>"))
		return
	}
	_, _ = w.Write(waveHeader(testRate, f.width, 16))
	w.(http.Flusher).Flush()
	next := time.NewTicker(time.Second / blocksPerSecond)
	defer next.Stop()
	for began := time.Now(); ; {
		f.mu.Lock()
		silent, floods, cut := f.silent, f.floods, f.cut
		block := make([]byte, waveFormat{testRate, f.width}.bytesOf(testRate/blocksPerSecond))
		for channel, sound := range f.played {
			if channel > f.width {
				continue
			}
			for frame, sample := range render(testRate/blocksPerSecond, time.Since(began).Seconds(), sound) {
				binary.LittleEndian.PutUint16(block[2*(frame*f.width+channel-1):], uint16(sample))
			}
		}
		f.mu.Unlock()
		if cut {
			panic(http.ErrAbortHandler)
		}
		if !silent {
			if _, err := w.Write(block); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
		if floods {
			continue
		}
		select {
		case <-next.C:
		case <-r.Context().Done():
			return
		}
	}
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
	audio := newFakeAudio(t)
	orNothing(sound)(audio)
	r := newRoom(t, append(append([]func(*world){tunes(440)}, changes...), func(w *world) { w.audio = audio })...)
	return &tunedRoom{r, audio}
}
