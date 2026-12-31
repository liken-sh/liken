package main

// What the chord finder hears of one input, song by song. A song is what sounds between two
// long silences, whoever plays it. The arithmetic is in the package chordear, which counts the
// time from the beginning of each song. Here that becomes the time at which somebody hears the
// sound.

import (
	"encoding/binary"
	"slices"
	"time"

	"github.com/liken-sh/liken/recording-operator/chordear"
)

const (
	// fullScale is one more than the largest sample.
	fullScale = 32768

	// soundLatency is how long a sound takes from the mixer's input through audio-api. Plan 5
	// measured 61 to 106 ms.
	soundLatency = 80 * time.Millisecond

	// quietInput is the peak below which no song plays, -60 dBFS as for the splitter.
	quietInput = fullScale / 1000

	// songGap is a silence after which another song begins. A break in the middle of a song is
	// mostly shorter. The arithmetic knows nothing about the next song then, and expects no
	// chords of the last one.
	songGap = 4 * time.Second

	// streamWindow is much shorter than clockWindow, because a block comes 20 times a second.
	// When some sound is lost on the way, the times are wrong for at most two of these.
	streamWindow = 3 * time.Second

	// songsHeard is how many songs are kept. With the splitter, somebody still hears the end of
	// one while the next arrives.
	songsHeard = 2
)

// songEar is what the finder needs of a chordear.Ear.
type songEar interface {
	Hear(samples []float32) bool
	Heard() time.Duration
	Silent() time.Duration
	At(place time.Duration, s *chordear.State)
	Restart()
	Later(on bool)
	End()
}

func newSongEar(rate int) (songEar, error) { return chordear.New(rate) }

// streamClock says when an input had a sample of one stream of audio-api. The samples come
// in blocks, and some come late, so the earliest ones count.
type streamClock struct {
	began time.Time
	remoteClock
}

func (c *streamClock) sent(place time.Duration) time.Time {
	return c.began.Add(c.local(place) - soundLatency)
}

// heardSong is a song on an input. Its first sample is at begins in the stream.
type heardSong struct {
	ear    songEar
	rate   int
	clock  *streamClock
	begins time.Duration
	// over means that nothing more comes.
	over bool
}

func (s *heardSong) sent(place time.Duration) time.Time { return s.clock.sent(s.begins + place) }

// inputSound takes the blocks of one stream after the other, and finds the songs in it.
type inputSound struct {
	newEar func(rate int) (songEar, error)

	// ended hears about each song that is over, and can be nil.
	ended func(*heardSong)

	// songs has the newest one last.
	songs []*heardSong

	// late means that people hear the input some seconds later, after the splitter. Then an ear
	// can use a net.
	late bool

	clock *streamClock
	// frames is how much of the stream came, and quiet how much silence is at its end.
	frames, quiet int64
	format        waveFormat
	numbers       []int
	mono          []float32
}

// open begins a stream. Nobody knows how much of the sound is missing before it, so a song
// that still plays is another one for the arithmetic.
func (p *inputSound) open(format waveFormat, numbers []int, now time.Time) {
	p.close()
	p.clock, p.frames, p.quiet, p.format, p.numbers = &streamClock{began: now, remoteClock: remoteClock{window: streamWindow}}, 0, 0, format, numbers
}

func (p *inputSound) close() {
	if last := p.last(); last != nil && !last.over {
		p.end(last)
	}
}

func (p *inputSound) end(song *heardSong) {
	song.over = true
	song.ear.End()
	if p.ended != nil {
		p.ended(song)
	}
}

func (p *inputSound) last() *heardSong {
	if len(p.songs) == 0 {
		return nil
	}
	return p.songs[len(p.songs)-1]
}

func (p *inputSound) length(frames int64) time.Duration {
	return time.Duration(float64(frames) / float64(p.format.rate) * float64(time.Second))
}

// hear takes one block.
func (p *inputSound) hear(block []byte, now time.Time) error {
	loud := p.mix(block)
	before := p.frames
	p.frames += int64(len(p.mono))
	p.clock.hear(p.length(p.frames), now.Sub(p.clock.began), now)
	if loud {
		p.quiet = 0
	} else {
		p.quiet += int64(len(p.mono))
	}
	song := p.last()
	if song == nil || song.over {
		if !loud {
			return nil
		}
		var err error
		if song, err = p.begin(p.length(before)); err != nil {
			return err
		}
	}
	song.ear.Later(p.late)
	song.ear.Hear(p.mono)
	if p.length(p.quiet) >= songGap {
		p.end(song)
	}
	return nil
}

// mix makes one channel of the input's, and reports whether it has sound.
func (p *inputSound) mix(block []byte) (loud bool) {
	frames := len(block) / p.format.bytesOf(1)
	if cap(p.mono) < frames {
		p.mono = make([]float32, frames)
	}
	p.mono = p.mono[:frames]
	scale := 1 / float32(fullScale) / float32(len(p.numbers))
	for frame := range p.mono {
		sum := int32(0)
		for _, number := range p.numbers {
			sample := int16(binary.LittleEndian.Uint16(block[2*(frame*p.format.channels+number-1):]))
			loud = loud || sample > quietInput || sample < -quietInput
			sum += int32(sample)
		}
		p.mono[frame] = float32(sum) * scale
	}
	return loud
}

// begin takes the ear of the oldest song, so that a song costs no memory.
func (p *inputSound) begin(place time.Duration) (*heardSong, error) {
	next := &heardSong{rate: p.format.rate, clock: p.clock, begins: place}
	if len(p.songs) == songsHeard {
		if oldest := p.songs[0]; oldest.rate == next.rate {
			next.ear = oldest.ear
			next.ear.Restart()
		}
		p.songs = slices.Delete(p.songs, 0, 1)
	}
	if next.ear == nil {
		ear, err := p.newEar(next.rate)
		if err != nil {
			return nil, err
		}
		next.ear = ear
	}
	p.songs = append(p.songs, next)
	return next, nil
}
