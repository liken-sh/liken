package main

import (
	"slices"
	"testing"
	"time"
)

// A line of levels every 50 ms, as the recorder sends them.
const levelStep = 50 * time.Millisecond

// stretchOfSound is how loud each track is for some time. A track that isn't there is
// quiet.
type stretchOfSound struct {
	lasts time.Duration
	peaks map[string]float64
}

func (l stretchOfSound) line() []heardLevel {
	var line []heardLevel
	for _, row := range deskInputs() {
		for _, name := range row.names() {
			peak, plays := l.peaks[name]
			if !plays {
				peak = -70
			}
			line = append(line, heardLevel{name, peak})
		}
	}
	return line
}

func TestWhoPlayedInATake(t *testing.T) {
	quiet := stretchOfSound{lasts: 5 * time.Second}
	type peaks = map[string]float64
	cases := []struct {
		name string
		// song is the room while the layers play and nobody records.
		song, take []stretchOfSound
		// notes has a pitch for each second of the take, and layers the pitch of a
		// layer.
		notes  map[string]float64
		layers []float64
		want   []string
	}{
		{name: "nobody", take: []stretchOfSound{quiet}},
		{name: "one input", take: []stretchOfSound{{5 * time.Second, peaks{"guitar": -20}}}, want: []string{"guitar"}},
		{name: "two at once, the louder one first", take: []stretchOfSound{{5 * time.Second, peaks{"guitar": -20, "vocal": -14}}}, want: []string{"vocal", "guitar"}},
		{name: "a guitar that the vocal microphone hears", take: []stretchOfSound{{5 * time.Second, peaks{"guitar": -14, "vocal": -34}}}, want: []string{"guitar"}},
		{name: "a quiet input", take: []stretchOfSound{{5 * time.Second, peaks{"bass": -50}}}, want: []string{"bass"}},
		{name: "a short knock beside a long take", take: []stretchOfSound{{200 * time.Millisecond, peaks{"vocal": -10}}, {5 * time.Second, peaks{"bass": -20}}}, want: []string{"bass"}},
		{name: "a pair", take: []stretchOfSound{{5 * time.Second, peaks{"overhead-left": -20, "overhead-right": -30}}}, want: []string{"overhead"}},
		{
			name: "loudspeakers in a microphone that stands open",
			song: []stretchOfSound{{5 * time.Second, peaks{"vocal": -30}}},
			take: []stretchOfSound{{5 * time.Second, peaks{"vocal": -30, "bass": -28}}}, want: []string{"bass", "vocal"},
		},
		{
			name: "loudspeakers louder than the player, with the notes of a layer",
			take: []stretchOfSound{{5 * time.Second, peaks{"vocal": -20, "bass": -30}}}, notes: map[string]float64{"vocal": 440, "bass": 55 * 1.5}, layers: []float64{220}, want: []string{"bass"},
		},
		{
			name: "somebody doubles a layer note for note",
			take: []stretchOfSound{{5 * time.Second, peaks{"guitar": -20}}}, notes: map[string]float64{"guitar": 440}, layers: []float64{440}, want: []string{"guitar"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ears, heard, now := &ears{}, tally{}, time.Unix(0, 0)
			hear := func(parts []stretchOfSound, song bool) {
				for _, part := range parts {
					for range int(part.lasts / levelStep) {
						now = now.Add(levelStep)
						ears.hear(now, part.line(), song)
					}
				}
			}
			hear([]stretchOfSound{quiet}, false)
			hear(c.song, true)
			for _, part := range c.take {
				for range int(part.lasts / levelStep) {
					heard.hear(ears, part.line(), levelStep, 0)
					for track, hertz := range c.notes {
						heard.hearNote(track, hertz, c.layers)
					}
				}
			}
			if got := whoPlayed(deskInputs(), heard); !slices.Equal(got, c.want) {
				t.Errorf("heard %v, want %v", got, c.want)
			}
		})
	}
}

func TestSomebodyWhoPractisesDoesNotMakeTheRoomLoud(t *testing.T) {
	ears, now := &ears{}, time.Unix(0, 0)
	for second := range 30 {
		peak := []float64{-66, -20, -18, -22}[second%4]
		ears.hear(now.Add(time.Duration(second)*time.Second), []heardLevel{{"guitar", peak}}, false)
	}
	if got := ears.quiet("guitar"); got != -66 {
		t.Errorf("a quiet guitar has %v dB, want its quietest second", got)
	}
	if got := ears.quiet("vocal"); got != unknownQuiet {
		t.Errorf("an input that nobody measured has %v dB, want %v", got, unknownQuiet)
	}
}

func TestTheBackingTrackIsNeverALayer(t *testing.T) {
	heard := tally{"phone": {rose: 100, up: time.Minute, top: -10}}
	if got := whoPlayed([]inputRow{{name: "phone", tracks: []inputTrack{{name: "phone"}}, backing: true}}, heard); len(got) != 0 {
		t.Errorf("heard %v, want nobody", got)
	}
}
