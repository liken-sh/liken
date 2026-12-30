package main

// What people hear of a song: the layers that the player loads, and how loud each
// one is.

import (
	"fmt"
	"slices"
	"strings"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// layerWave is the version of a layer's sound. sound says what is in it.
type layerWave struct {
	sound   string
	version int64
}

// tellPlayer sends the layers and how loud each one is, when they changed.
func (p *pages) tellPlayer(f facts) {
	s := p.song
	song := s.heardSong()
	if !s.taking() && !s.solos(song) {
		// The next solo is a new one.
		clear(s.joined)
	}
	frames := map[string]int64{}
	if f.room.shown != nil && f.room.saved != nil {
		frames[f.room.shown.Metadata.UID] = f.room.saved.Frames
	}
	load := loadOf(song, frames, f.mounted, sideOf)
	load.Song = s.key
	if s.load == nil || !sameLoad(*s.load, load) {
		load.Generation = p.number(f)
		s.load = &load
		p.do(load)
	}
	if mix := s.mixOf(song); s.mix == nil || !sameMix(*s.mix, mix) {
		s.mix = &mix
		p.do(mix)
	}
}

// sideOf puts the two tracks of a pair on their sides, and any other one in the
// middle. One side of a pair alone is in the middle too.
func sideOf(take *recording.Take, name string) (left, right float64) {
	if base, is := strings.CutSuffix(name, "-left"); is && slices.Contains(take.Inputs, base+"-right") {
		return 1, 0
	}
	if base, is := strings.CutSuffix(name, "-right"); is && slices.Contains(take.Inputs, base+"-left") {
		return 0, 1
	}
	return 1, 1
}

// sameLoad reports whether the player needs nothing new. The files of the room
// grow all the time, and that matters only when a layer needs the new part.
func sameLoad(a, b playerLoad) bool {
	same := slices.EqualFunc(a.Layers, b.Layers, func(x, y playerLayer) bool {
		return x.ID == y.ID && slices.EqualFunc(x.Pieces, y.Pieces, func(p, q playerPiece) bool {
			return p.Recording == q.Recording && p.From == q.From && p.Frames == q.Frames && p.At == q.At && slices.Equal(p.Tracks, q.Tracks)
		})
	})
	return same && a.Song == b.Song && slices.EqualFunc(a.Recordings, b.Recordings, func(x, y playerRecording) bool {
		return x.UID == y.UID && x.SampleRate == y.SampleRate && x.Directory == y.Directory && (x.Frames >= y.Frames || x.Frames >= needed(b, y.UID))
	})
}

// needed returns how many frames of a file the layers play.
func needed(load playerLoad, uid string) int64 {
	var frames int64
	for _, layer := range load.Layers {
		for _, piece := range layer.Pieces {
			if piece.Recording == uid {
				frames = max(frames, piece.From+piece.Frames)
			}
		}
	}
	return frames
}

// solos reports whether a solo is on. One of the layer that somebody replaces
// doesn't count, because everything would be silent.
func (s *openedSong) solos(song *recording.Song) bool {
	if s.taking() && s.run.soloed {
		return true
	}
	return slices.ContainsFunc(song.Spec.Layers, func(l recording.Layer) bool {
		return l.Soloed && sounds(song, l) && !(s.taking() && s.run.layer == l.ID)
	})
}

// hears reports whether people hear a layer. A solo wins over a mute.
func (s *openedSong) hears(song *recording.Song, layer recording.Layer) bool {
	if s.solos(song) {
		return layer.Soloed || s.joined[layer.ID]
	}
	return !layer.Muted
}

func (s *openedSong) mixOf(song *recording.Song) playerMix {
	mix := playerMix{Layers: map[string]float64{}}
	for _, layer := range song.Spec.Layers {
		mix.Layers[layer.ID] = 0
		if s.hears(song, layer) {
			mix.Layers[layer.ID] = 1
		}
	}
	if click := song.Spec.Click; click != nil {
		mix.Click = &playerClick{BeatsPerMinute: click.BeatsPerMinute, Beats: click.Beats, Unit: click.Unit, Muted: click.Muted}
	}
	return mix
}

func sameMix(a, b playerMix) bool {
	if len(a.Layers) != len(b.Layers) || (a.Click == nil) != (b.Click == nil) || a.Click != nil && *a.Click != *b.Click {
		return false
	}
	for id, loud := range b.Layers {
		if held, known := a.Layers[id]; !known || held != loud {
			return false
		}
	}
	return true
}

// waveOf returns the name of a layer's wave. It changes with the sound.
func (s *openedSong) waveOf(song *recording.Song, layer recording.Layer) string {
	sound := ""
	for _, piece := range song.Pieces(layer) {
		if !piece.Open {
			sound += fmt.Sprint(piece.Take.Recording.UID, piece.Take.Inputs, piece.From, piece.Frames, piece.At, ";")
		}
	}
	held, known := s.waves[layer.ID]
	if !known || held.sound != sound {
		s.newest++
		held = layerWave{sound: sound, version: s.newest}
		s.waves[layer.ID] = held
	}
	return fmt.Sprintf("%s-%d", layer.ID, held.version)
}

// layersOfWaves returns the layer of each wave that a row names, for GET /waves. It
// leaves out a layer that the player doesn't load, because the screen would ask for
// its wave again and again.
func (p *pages) layersOfWaves() map[string]string {
	layers := map[string]string{}
	if p.song == nil || p.song.load == nil {
		return layers
	}
	for _, loaded := range p.song.load.Layers {
		if wave, named := p.song.waves[loaded.ID]; named {
			layers[fmt.Sprintf("%s-%d", loaded.ID, wave.version)] = loaded.ID
		}
	}
	return layers
}
