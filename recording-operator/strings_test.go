package main

// Strings that somebody plucks and strums, through the real chord finder and what the tuner said
// about them.

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"slices"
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

// tunedStrings is what the tuner heard in a sound of inThePlace, 20 times a second. hertz is 0
// without a pitch, and several has the places in hertz whose pitch is the one of a chord.
//
// testdata/tuner-strings.jsonl has the answers of the detector that the tuner had in Go. No test of
// recorder/ makes these sounds, because they come from Go's random numbers. Its tests compare the
// detector there with the one in Go on the sounds of recorder/testdata/tuner-sounds.jsonl.
type tunedStrings struct {
	Sound   string    `json:"sound"`
	Hertz   []float64 `json:"hertz"`
	Several []int     `json:"several"`
}

func tunedStringsOf(t *testing.T, sound string) tunedStrings {
	t.Helper()
	body, err := os.ReadFile("testdata/tuner-strings.jsonl")
	if err != nil {
		t.Fatalf("reading what the tuner heard: %v", err)
	}
	for line := range strings.Lines(string(body)) {
		var each tunedStrings
		if err := json.Unmarshal([]byte(line), &each); err != nil {
			t.Fatalf("decoding what the tuner heard: %v", err)
		}
		if each.Sound == sound {
			return each
		}
	}
	t.Fatalf("nobody recorded what the tuner heard of %s", sound)
	return tunedStrings{}
}

// placeAfter is what the tuner's place had from a time after the strike on.
type placeAfter struct {
	entry int
	since time.Duration
	what  string
}

// inThePlace plays 2 seconds for each entry, and says what the tuner's place had. The tuner heard
// the same sound under its name.
func inThePlace(t *testing.T, name string, played ...[]float64) (had []placeAfter) {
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
	tuner, feed, place, note, last := tunedStringsOf(t, name), &chordFeed{}, tunersPlace{}, 0, ""
	if blocks := len(sound) / block; len(tuner.Hertz) != blocks {
		t.Fatalf("the tuner heard %d blocks of %s, want %d", len(tuner.Hertz), name, blocks)
	}
	for index := 0; len(sound) >= block; sound, index = sound[block:], index+1 {
		now = now.Add(time.Second / blocksPerSecond)
		var samples []byte
		for _, value := range sound[:block] {
			samples = binary.LittleEndian.AppendUint16(samples, uint16(int16(value*32767)))
		}
		if err := hears.hear(samples, now); err != nil {
			t.Fatal(err)
		}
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
		if hertz := tuner.Hertz[index]; hertz > 0 {
			note = pitchOf(hertz, 440, note).Note
			is = note
		}
		what, _, isNote := place.look(now, feed.take().of("guitar"), is, slices.Contains(tuner.Several, index))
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
			for _, had := range inThePlace(t, name, each.played...) {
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
	had := inThePlace(t, "four chords", am, f, c, g)
	if len(had) != 4 {
		t.Fatalf("the place had %v, want one name for each chord", had)
	}
	for _, each := range had[1:] {
		if each.since > 400*time.Millisecond {
			t.Errorf("%s is there %v after the strum, want 0.4 s at most", each.what, each.since)
		}
	}
}
