package main

// Strings that somebody plucks and strums, through the real tuner and the real chord finder.

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
)

// plucked adds a string to a sound. What goes around in it loses its high notes first.
func plucked(to []float64, note, rate float64, chance *rand.Rand) {
	period := rate / (440 * math.Pow(2, (note-69)/12))
	line := make([]float64, int(period-.5))
	rest := period - .5 - float64(len(line))
	bend := (1 - rest) / (1 + rest)
	for index := range line {
		line[index] = .5 - float64(index)/float64(len(line)) + .05*chance.NormFloat64()
		if peak := len(line) / 5; index < peak {
			line[index] = float64(index)/float64(peak) - .5 + .05*chance.NormFloat64()
		}
	}
	var out, before, passed float64
	for index := range to {
		value := line[index%len(line)]
		soft := .999 * (value + before) / 2
		out = bend*soft + passed - bend*out
		passed, before = soft, value
		line[index%len(line)] = out
		to[index] += .08 * out
	}
}

// placeAfter is what the tuner's place had from a time after the strike on.
type placeAfter struct {
	entry int
	since time.Duration
	what  string
}

// inThePlace plays 2 seconds for each entry, and says what the tuner's place had.
func inThePlace(t *testing.T, played ...[]float64) (had []placeAfter) {
	t.Helper()
	const rate, lasts, block = 48000, 2 * 48000, 48000 / blocksPerSecond
	chance, sound := rand.New(rand.NewPCG(1, 2)), make([]float64, lasts*len(played))
	for index, notes := range played {
		for place, note := range notes {
			from := index*lasts + place*rate/100
			plucked(sound[from:(index+1)*lasts-rate/8], note, rate, chance)
		}
	}
	program := newChordsProgram(t.Context(), tunerWish{inputs: []chordsInput{{"guitar", []int{1}, false}}}, audioAccess{}, nil, func(string) {})
	began, format := time.Unix(1_000_000, 0), waveFormat{rate, 1}
	now := began
	program.atOnce.take(0, now)
	hears := &program.inputs[0].sound
	hears.open(format, []int{1}, now)
	ear, feed, place, note, last := newTunerEar(format, []int{1}), &chordFeed{}, tunersPlace{}, 0, ""
	for ; len(sound) >= block; sound = sound[block:] {
		now = now.Add(time.Second / blocksPerSecond)
		var samples []byte
		for _, value := range sound[:block] {
			samples = binary.LittleEndian.AppendUint16(samples, uint16(int16(value*32767)))
		}
		if err := hears.hear(samples, now); err != nil {
			t.Fatal(err)
		}
		pitches, _ := ear.hear(samples)
		body, err := json.Marshal(program.state(now))
		if err != nil {
			t.Fatal(err)
		}
		line, err := readChordLine(body)
		if err != nil {
			t.Fatal(err)
		}
		feed.hear(line, now)
		is := 0
		if pitches[0] > 0 {
			note = pitchOf(pitches[0], 440, note).Note
			is = note
		}
		what, _, isNote := place.look(now, feed.take().of("guitar"), is, ear.several()[0])
		if isNote {
			what = strconv.Itoa(is)
		}
		if what != "" && what != last {
			last = what
			since := now.Sub(began)
			had = append(had, placeAfter{int(since / (2 * time.Second)), since % (2 * time.Second), what})
		}
	}
	return had
}

func TestStringsInTheTunersPlace(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("this only computes, for some seconds")
	}
	am, f, c, g, em := []float64{45, 52, 57, 60, 64}, []float64{41, 48, 53, 57, 60, 65}, []float64{48, 52, 55, 60, 64}, []float64{43, 47, 50, 55, 59, 67}, []float64{40, 47, 52, 55, 59, 64}
	for name, each := range map[string]struct {
		played [][]float64
		want   string
	}{
		"chords":               {[][]float64{am, f, c, g, em}, "Am F C G Em"},
		"tuning all strings":   {[][]float64{{40}, {45}, {50}, {55}, {59}, {64}}, "40 45 50 55 59 64"},
		"a melody":             {[][]float64{{57}, {59}, {60}, {62}, {64}}, "57 59 60 62 64"},
		"strings after chords": {[][]float64{am, c, {50}, {55}}, "Am C 50 55"},
		"chords after strings": {[][]float64{{45}, {50}, g, c}, "45 50 G C"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var names []string
			for _, had := range inThePlace(t, each.played...) {
				names = append(names, had.what)
			}
			if got := strings.Join(names, " "); got != each.want {
				t.Errorf("the tuner's place had %q, want %q", got, each.want)
			}
		})
	}
}

// Somebody who changes chords each second reads each name while it still sounds. The first chord
// after a silence takes longer, because the finder isn't sure of it yet.
func TestAChordIsInTheTunersPlaceSoonAfterTheStrum(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("this only computes, for some seconds")
	}
	am, f, c, g := []float64{45, 52, 57, 60, 64}, []float64{41, 48, 53, 57, 60, 65}, []float64{48, 52, 55, 60, 64}, []float64{43, 47, 50, 55, 59, 67}
	had := inThePlace(t, am, f, c, g)
	if len(had) != 4 {
		t.Fatalf("the place had %v, want one name for each chord", had)
	}
	for _, each := range had[1:] {
		if each.since > 400*time.Millisecond {
			t.Errorf("%s is there %v after the strum, want 0.4 s at most", each.what, each.since)
		}
	}
}
