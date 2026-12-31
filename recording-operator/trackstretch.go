package main

// The sound and the chords of a stretch of the recorder's files (recorder/README.md): a whole
// session in the archive, or one take in the outbox while the recorder still writes. It only
// reads, and it takes no lock.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/liken-sh/liken/recording-operator/chordear"
	"github.com/liken-sh/liken/recording-operator/chordnet"
)

// trackStretch is a part of some tracks of one session, which together are one sound.
type trackStretch struct {
	// root is the session's directory in the outbox or in the archive. Whoever opened it closes it.
	root *os.Root
	// tracks has the names of the tracks, without .wav.
	tracks     []string
	sampleRate int
	// from is the first frame, and frames is the length. The files must have all of it.
	from, frames int64
	// grid is nil for a sound without a tempo.
	grid *beatGrid
}

// beatGrid is a tempo that people played to. With it, a chord begins on a beat.
type beatGrid struct {
	// first is a frame of the files on which a bar begins. It can be before the stretch.
	first int64
	// length is how many frames a beat has, and meter how many beats a bar.
	length float64
	meter  int
}

var (
	// errNoTrack is a file that is no track with this sample rate.
	errNoTrack = errors.New("it isn't one of the recorder's WAV files")
	// errTrackShort is a file that doesn't have all of the stretch. One that still grows can have
	// it later.
	errTrackShort = errors.New("it doesn't have all of the audio")
)

// trackError is a fault of one file. It wraps errNoTrack, errTrackShort, fs.ErrNotExist, or
// another fault of the volume.
type trackError struct {
	file string
	err  error
}

func (e *trackError) Error() string { return fmt.Sprintf("reading %s: %v", e.file, e.err) }
func (e *trackError) Unwrap() error { return e.err }

// chordsOfStretch names the chords in the mix of the tracks. The places of the chords count from
// the start of the files. Where something sounds whose name isn't sure, there is one with an
// empty name. Without a model, it hears with the arithmetic alone.
//
// The memory doesn't grow with the length, but for the chords themselves.
func chordsOfStretch(ctx context.Context, s trackStretch, model *chordnet.Model) ([]placedName, error) {
	reader, err := openStretch(s)
	if err != nil {
		return nil, err
	}
	defer reader.close()
	ear, err := newFileEar(s.sampleRate, s.from, model)
	if err != nil {
		return nil, fmt.Errorf("can't hear chords at %d Hz: %w", s.sampleRate, err)
	}
	ear.grid = s.grid
	sound := make([]float32, max(s.sampleRate/10, 1))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count, err := reader.read(sound)
		if err == io.EOF {
			ear.end()
			return ear.chords, nil
		}
		if err != nil {
			return nil, err
		}
		ear.hear(sound[:count])
	}
}

// stretchReader reads the mix of the tracks.
type stretchReader struct {
	tracks []*trackReader
	left   int64
}

func openStretch(s trackStretch) (*stretchReader, error) {
	r := &stretchReader{left: s.frames}
	for _, name := range s.tracks {
		track, err := openTrack(s, name)
		if err != nil {
			r.close()
			return nil, &trackError{name + ".wav", err}
		}
		r.tracks = append(r.tracks, track)
	}
	return r, nil
}

// read fills sound with the next samples, from -1 to 1, and returns how many there are. After
// the last one it returns io.EOF.
func (r *stretchReader) read(sound []float32) (int, error) {
	if r.left <= 0 {
		return 0, io.EOF
	}
	sound = sound[:min(int64(len(sound)), r.left)]
	clear(sound)
	for _, track := range r.tracks {
		if err := track.add(sound, 1/float32(fullTrack)/float32(len(r.tracks))); err != nil {
			return 0, &trackError{track.name + ".wav", err}
		}
	}
	r.left -= int64(len(sound))
	return len(sound), nil
}

func (r *stretchReader) close() {
	for _, track := range r.tracks {
		_ = track.file.Close()
	}
}

type trackReader struct {
	name   string
	file   *os.File
	stream *bufio.Reader
	block  []byte
}

const (
	trackBits  = 24
	trackBytes = trackBits / 8
	fullTrack  = 1 << (trackBits - 1)
)

// openTrack finds the first sample of the stretch in a mono 24-bit WAV file, which is RF64 from
// 4 GiB on.
func openTrack(s trackStretch, name string) (*trackReader, error) {
	// Without O_NONBLOCK, a named pipe would hold the program until somebody writes to it.
	file, err := s.root.OpenFile(name+".wav", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	about, err := file.Stat()
	if err == nil && !about.Mode().IsRegular() {
		err = fmt.Errorf("%w: it isn't a regular file", errNoTrack)
	}
	var at int64
	if err == nil {
		at, err = findSamples(bufio.NewReader(file), s.sampleRate)
	}
	if err == nil {
		err = seekStretch(file, at, s)
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &trackReader{name: name, file: file, stream: bufio.NewReaderSize(file, 1<<18)}, nil
}

func seekStretch(file *os.File, samples int64, s trackStretch) error {
	about, err := file.Stat()
	if err != nil {
		return err
	}
	if has := (about.Size() - samples) / trackBytes; s.from < 0 || has < s.from+s.frames {
		return fmt.Errorf("%w: it has %d frames, and the stretch is from %d to %d", errTrackShort, has, s.from, s.from+s.frames)
	}
	_, err = file.Seek(samples+s.from*trackBytes, io.SeekStart)
	return err
}

// findSamples reads up to the first sample, and returns its place in the file. The sizes in the
// header don't count, because they have only 32 bits, and a recorder that runs is behind with them.
func findSamples(stream io.Reader, rate int) (int64, error) {
	var riff [12]byte
	if _, err := io.ReadFull(stream, riff[:]); err != nil || string(riff[:4]) != "RIFF" && string(riff[:4]) != "RF64" || string(riff[8:]) != "WAVE" {
		return 0, fmt.Errorf("%w", errNoTrack)
	}
	at, known := int64(len(riff)), false
	for {
		var head [8]byte
		if _, err := io.ReadFull(stream, head[:]); err != nil {
			return 0, fmt.Errorf("%w: its header ends too early", errNoTrack)
		}
		at += int64(len(head))
		if string(head[:4]) == "data" {
			if !known {
				return 0, fmt.Errorf("%w: its header has no format", errNoTrack)
			}
			return at, nil
		}
		size := int64(leUint32(head[4:]))
		if size > longestChunk {
			return 0, fmt.Errorf("%w: its header has a chunk of %d bytes", errNoTrack, size)
		}
		body := make([]byte, size+size%2)
		if _, err := io.ReadFull(stream, body); err != nil {
			return 0, fmt.Errorf("%w: its header ends too early", errNoTrack)
		}
		at += int64(len(body))
		if string(head[:4]) == "fmt " {
			if len(body) < 16 || body[2] != 1 || body[3] != 0 || int(leUint32(body[4:])) != rate || body[14] != trackBits {
				return 0, fmt.Errorf("%w: its format isn't one channel of %d bits at %d Hz", errNoTrack, trackBits, rate)
			}
			known = true
		}
	}
}

func leUint32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

// add adds the next samples to sound, each multiplied by scale.
func (r *trackReader) add(sound []float32, scale float32) error {
	if size := trackBytes * len(sound); cap(r.block) < size {
		r.block = make([]byte, size)
	}
	block := r.block[:trackBytes*len(sound)]
	if _, err := io.ReadFull(r.stream, block); err != nil {
		return err
	}
	for frame := range sound {
		b := block[trackBytes*frame:]
		sample := int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24) >> 8
		sound[frame] += float32(sample) * scale
	}
	return nil
}

// quietTrack is the peak below which nobody plays, as quietInput is for the finder.
const quietTrack = float32(quietInput) / fullScale

const (
	// settledAfter is how far behind the sound a chord is final. An ear with a net goes back 10 s
	// for the last time, and then it can still join a slip of the ear to the chord before it.
	settledAfter = 15 * time.Second

	// takenEvery is how often the ear is asked. A State has the last 32 chords, and one lasts 0.4 s
	// at least.
	takenEvery = 5 * time.Second
)

// fileEar finds the songs in a file and the chords in each of them. A long silence costs almost
// no time, because nothing hears it.
type fileEar struct {
	rate int
	ear  *chordear.Ear

	// frames is the place in the files up to which it heard, began is where the song did, and quiet how much silence is at the
	// end. playing says whether there is a song.
	frames, began, quiet int64
	playing              bool

	// grid can be nil, and told is the number of the next beat that the ear doesn't know.
	grid *beatGrid
	told int64

	asked time.Duration
	state chordear.State

	chords []placedName
}

// newFileEar returns an ear for a sound whose first sample is at a frame of the files.
func newFileEar(rate int, from int64, model *chordnet.Model) (*fileEar, error) {
	if model == nil {
		ear, err := chordear.New(rate)
		return &fileEar{rate: rate, ear: ear, frames: from}, err
	}
	ear, err := chordear.NewWith(rate, chordnet.New(model))
	return &fileEar{rate: rate, ear: ear, frames: from}, err
}

func (f *fileEar) hear(block []float32) {
	loud := slices.ContainsFunc(block, func(sample float32) bool { return sample > quietTrack || sample < -quietTrack })
	before := f.frames
	f.frames += int64(len(block))
	f.quiet += int64(len(block))
	if loud {
		f.quiet = 0
	}
	if !f.playing {
		if !loud {
			return
		}
		f.playing, f.began, f.asked = true, before, 0
		f.ear.Restart()
		f.ear.Later(true)
		if f.grid != nil {
			f.told = f.grid.number(f.began)
		}
	}
	if f.grid != nil {
		f.tell()
	}
	f.ear.Hear(block)
	if heard := f.ear.Heard(); heard-f.asked >= settledAfter+takenEvery {
		f.asked = heard - settledAfter
		f.take(f.asked)
	}
	if f.quiet >= int64(songGap.Seconds()*float64(f.rate)) {
		f.end()
	}
}

// tell tells the ear about the beats up to one beat after the sound.
func (f *fileEar) tell() {
	for ; f.grid.place(f.told) < f.frames+int64(f.grid.length); f.told++ {
		at := float64(f.grid.place(f.told)-f.began) / float64(f.rate)
		meter := int64(f.grid.meter)
		f.ear.Beat(chordear.Beat{At: time.Duration(at * float64(time.Second)), Place: int((f.told%meter + meter) % meter), Meter: f.grid.meter})
	}
}

// number is the last beat at a frame or before it, where 0 is the first one, and place is the
// frame of a beat.
func (g *beatGrid) number(frame int64) int64 {
	return int64(math.Floor(float64(frame-g.first) / g.length))
}

func (g *beatGrid) place(number int64) int64 {
	return g.first + int64(math.Round(float64(number)*g.length))
}

// onBeat moves a place that is a tenth of a second or less from a beat to that beat. The ear
// knows a place only to a tenth of a second.
func (g *beatGrid) onBeat(frame int64, rate int) int64 {
	beat := g.place(int64(math.Round(float64(frame-g.first) / g.length)))
	if off := frame - beat; off <= int64(rate/10) && off >= -int64(rate/10) {
		return beat
	}
	return frame
}

// end takes the last chords of a song.
func (f *fileEar) end() {
	if !f.playing {
		return
	}
	f.playing = false
	f.ear.End()
	f.take(f.ear.Heard())
	if now := f.state.Now; f.state.Sounds {
		now.To = f.ear.Heard()
		f.keep(now)
	}
}

// take keeps the chords that were over at a place of the song.
func (f *fileEar) take(place time.Duration) {
	f.ear.At(place, &f.state)
	for _, chord := range f.state.Past {
		f.keep(chord)
	}
}

// keep adds a chord that isn't there yet. The ear can still move the end of the last one that it
// named, so a newer word about it counts. Two in a row that aren't sure are one.
func (f *fileEar) keep(chord chordear.Heard) {
	from, to := f.frame(chord.From), min(f.frame(chord.To), f.frames)
	if f.grid != nil {
		from, to = f.grid.onBeat(from, f.rate), min(f.grid.onBeat(to, f.rate), f.frames)
	}
	next := placedName{from: max(from, f.began), frames: to - max(from, f.began)}
	if chord.Sure {
		next.name = chord.Chord.Name()
	}
	if len(f.chords) > 0 {
		last := &f.chords[len(f.chords)-1]
		switch end := next.from + next.frames; {
		case next.from < last.from || next.frames <= 0:
			return
		case next.from == last.from:
			*last = next
			return
		case next.name == "" && last.name == "" && next.from <= last.from+last.frames:
			last.frames = max(end-last.from, last.frames)
			return
		}
		last.frames = min(last.frames, next.from-last.from)
	}
	if next.frames > 0 {
		f.chords = append(f.chords, next)
	}
}

func (f *fileEar) frame(place time.Duration) int64 {
	return f.began + int64(math.Round(place.Seconds()*float64(f.rate)))
}
