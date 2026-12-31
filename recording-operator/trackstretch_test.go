package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"math"
	"os"
	"testing"

	"github.com/liken-sh/liken/recording-operator/chordnet"
)

// A take is a part of files that the recorder still writes. The header then says less than the
// file has.
func TestTheChordsOfAStretchOfFilesThatStillGrow(t *testing.T) {
	skipsComputing(t)
	t.Parallel()
	s := newArchivedSession(t, 16000, 40)
	s.track(t, "left", lowPiano)
	s.track(t, "right", lowPiano)
	for _, name := range []string{"left.wav", "right.wav"} {
		body, err := os.ReadFile(s.path(name))
		if err != nil {
			t.Fatal(err)
		}
		binary.LittleEndian.PutUint32(body[76:], 3*16000)
		s.write(t, name, append(body, 1, 2)) // a frame that is half written
	}
	own, err := chordnet.Own()
	if err != nil {
		t.Fatal(err)
	}
	whole := trackStretch{root: s.open(t), tracks: []string{"left", "right"}, sampleRate: 16000, frames: s.frames}
	all, err := chordsOfStretch(context.Background(), whole, own)
	if err != nil || len(all) < 3 {
		t.Fatalf("the files have the chords %+v (%v)", all, err)
	}
	part := whole
	part.from, part.frames = 8*16000, 16*16000
	some, err := chordsOfStretch(context.Background(), part, own)
	if err != nil || len(some) == 0 {
		t.Fatalf("the stretch has the chords %+v (%v)", some, err)
	}
	for _, chord := range some {
		if chord.from < part.from || chord.from+chord.frames > part.from+part.frames {
			t.Errorf("the chord %+v is outside of the stretch %+v", chord, part)
		}
		// Its place counts from the start of the files, as in all of them.
		middle, found := chord.from+chord.frames/2, false
		for _, other := range all {
			found = found || other.name == chord.name && other.from <= middle && middle < other.from+other.frames
		}
		if !found {
			t.Errorf("the stretch has %+v, and the files have %+v", chord, all)
		}
	}
}

func TestAStretchThatCannotBeRead(t *testing.T) {
	t.Parallel()
	s := newArchivedSession(t, 16000, 2)
	s.track(t, "piano", lowPiano)
	s.write(t, "words.wav", []byte("a note about the piano"))
	root := s.open(t)
	stopped, stop := context.WithCancel(context.Background())
	stop()
	cases := map[string]struct {
		ctx     context.Context
		stretch trackStretch
		want    error
	}{
		"no file":                  {context.Background(), trackStretch{tracks: []string{"banjo"}, frames: 1}, fs.ErrNotExist},
		"no WAVE file":             {context.Background(), trackStretch{tracks: []string{"words"}, frames: 1}, errNoTrack},
		"it isn't written yet":     {context.Background(), trackStretch{tracks: []string{"piano"}, from: s.frames - 10, frames: 11}, errTrackShort},
		"a place before the start": {context.Background(), trackStretch{tracks: []string{"piano"}, from: -1, frames: 2}, errTrackShort},
		"nobody wants it any more": {stopped, trackStretch{tracks: []string{"piano"}, frames: 1}, context.Canceled},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.stretch.root, c.stretch.sampleRate = root, 16000
			if chords, err := chordsOfStretch(c.ctx, c.stretch, nil); !errors.Is(err, c.want) {
				t.Errorf("the result is %+v and %v, want %v", chords, err, c.want)
			}
		})
	}
}

// The name of a track comes from outside, and must not lead to the files of somebody else.
func TestAStretchStaysInItsDirectory(t *testing.T) {
	t.Parallel()
	s, other := newArchivedSession(t, 16000, 2), newArchivedSession(t, 16000, 2)
	other.track(t, "piano", lowPiano)
	if err := os.Symlink(other.path("piano.wav"), s.path("piano.wav")); err != nil {
		t.Fatal(err)
	}
	if reader, err := openStretch(trackStretch{root: s.open(t), tracks: []string{"piano"}, sampleRate: 16000, frames: 1}); err == nil {
		reader.close()
		t.Error("it opened a file of another directory")
	}
}

// A row of names must not have a silent gap where somebody plays.
func TestAPlaceWithoutASureNameIsInTheStretch(t *testing.T) {
	skipsComputing(t)
	t.Parallel()
	s := newArchivedSession(t, 16000, 30)
	next := uint32(1)
	s.track(t, "mix", func(seconds float64) float64 {
		switch next = next*1664525 + 1013904223; {
		case seconds < 8:
			return lowPiano(seconds)
		case seconds < 24:
			return 0.2 * (float64(next)/math.MaxUint32 - 0.5)
		}
		return 0
	})
	chords, err := chordsOfStretch(context.Background(), trackStretch{root: s.open(t), tracks: []string{"mix"}, sampleRate: 16000, frames: s.frames}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var unsure []placedName
	for index, chord := range chords {
		if chord.name == "" {
			unsure = append(unsure, chord)
		}
		if index > 0 && chord.from < chords[index-1].from+chords[index-1].frames {
			t.Errorf("%+v begins before the end of %+v", chord, chords[index-1])
		}
	}
	if len(unsure) == 0 || unsure[len(unsure)-1].frames < 8*16000 {
		t.Errorf("the noise is %+v in %+v, want one long place without a name", unsure, chords)
	}
}

// open returns the session's directory, as somebody who reads its files has it.
func (s *archivedSession) open(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(s.path(""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}
