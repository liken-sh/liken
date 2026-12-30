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
	t.Parallel()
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
		// want is the take, and also what sounded beside it.
		want, also []string
	}{
		{name: "nobody", take: []stretchOfSound{quiet}},
		{name: "one input", take: []stretchOfSound{{5 * time.Second, peaks{"guitar": -20}}}, want: []string{"guitar"}},
		{name: "two at once, the louder one first", take: []stretchOfSound{{5 * time.Second, peaks{"guitar": -20, "vocal": -14}}}, want: []string{"vocal", "guitar"}},
		{name: "a guitar that the vocal microphone hears", take: []stretchOfSound{{5 * time.Second, peaks{"guitar": -14, "vocal": -34}}}, want: []string{"guitar"}},
		{name: "a voice that is a little below the guitar", take: []stretchOfSound{{5 * time.Second, peaks{"guitar": -14, "vocal": -25}}}, want: []string{"guitar", "vocal"}},
		{name: "one loud moment of the guitar in the vocal microphone", take: []stretchOfSound{{5 * time.Second, peaks{"guitar": -20, "vocal": -42}}, {time.Second, peaks{"guitar": -6, "vocal": -28}}, {5 * time.Second, peaks{"guitar": -20, "vocal": -42}}}, want: []string{"guitar"}},
		{name: "somebody who sings in the last part of a long take", take: []stretchOfSound{{70 * time.Second, peaks{"guitar": -16, "vocal": -40}}, {10 * time.Second, peaks{"guitar": -16, "vocal": -22}}}, want: []string{"guitar", "vocal"}},
		{name: "a few words in a long take", take: []stretchOfSound{{70 * time.Second, peaks{"guitar": -16, "vocal": -40}}, {4 * time.Second, peaks{"guitar": -16, "vocal": -22}}}, want: []string{"guitar"}, also: []string{"vocal"}},
		{name: "a take with long pauses", take: []stretchOfSound{{4 * time.Second, peaks{"guitar": -16, "vocal": -22}}, {60 * time.Second, nil}}, want: []string{"guitar", "vocal"}},
		{name: "a backing track is louder than everybody", take: []stretchOfSound{{5 * time.Second, peaks{"phone": -3, "guitar": -20, "vocal": -24}}}, want: []string{"guitar", "vocal"}},
		{name: "a quiet input", take: []stretchOfSound{{5 * time.Second, peaks{"bass": -50}}}, want: []string{"bass"}},
		{name: "a short knock beside a long take", take: []stretchOfSound{{200 * time.Millisecond, peaks{"vocal": -10}}, {5 * time.Second, peaks{"bass": -20}}}, want: []string{"bass"}},
		{name: "a pair", take: []stretchOfSound{{5 * time.Second, peaks{"overhead-left": -20, "overhead-right": -30}}}, want: []string{"overhead"}},
		{
			name: "loudspeakers in a microphone that stands open",
			song: []stretchOfSound{{5 * time.Second, peaks{"vocal": -30}}},
			take: []stretchOfSound{{5 * time.Second, peaks{"vocal": -30, "bass": -28}}}, want: []string{"bass"}, also: []string{"vocal"},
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
			if got, also := whoPlayed(deskInputs(), heard); !slices.Equal(got, c.want) || !slices.Equal(also, c.also) {
				t.Errorf("heard %v and also %v, want %v and %v", got, also, c.want, c.also)
			}
		})
	}
}

func TestSomebodyWhoPractisesDoesNotMakeTheRoomLoud(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	heard := tally{"phone": {rose: 100, up: time.Minute, top: -10}}
	if got, _ := whoPlayed([]inputRow{{name: "phone", tracks: []inputTrack{{name: "phone"}}, backing: true}}, heard); len(got) != 0 {
		t.Errorf("heard %v, want nobody", got)
	}
}

func TestTheAnswerFollowsWhatAnAttemptHears(t *testing.T) {
	t.Parallel()
	type peaks = map[string]float64
	ears, job := &ears{}, run{early: tally{}, tally: tally{}}
	ears.hear(time.Unix(0, 0), stretchOfSound{}.line(), false)
	play := func(inside bool, loud peaks) {
		for range int(5 * time.Second / levelStep) {
			job.tallyOf(inside).hear(ears, stretchOfSound{peaks: loud}.line(), levelStep, 0)
			job.whoHeard.lines++
		}
	}
	steps := []struct {
		name   string
		does   func()
		inside bool
		inputs []inputRow
		want   []string
	}{
		{name: "nobody", does: func() {}, inputs: deskInputs()},
		{name: "a guitar before the place", does: func() { play(false, peaks{"guitar": -20}) }, inputs: deskInputs(), want: []string{"guitar"}},
		{name: "nobody after it yet", does: func() {}, inside: true, inputs: deskInputs()},
		{name: "a bass after it", does: func() { play(true, peaks{"bass": -20}) }, inside: true, inputs: deskInputs(), want: []string{"bass"}},
		{name: "a louder vocal", does: func() { play(true, peaks{"vocal": -5}) }, inside: true, inputs: deskInputs(), want: []string{"vocal"}},
		{name: "an input less", does: func() {}, inside: true, inputs: slices.DeleteFunc(deskInputs(), func(r inputRow) bool { return r.name == "vocal" }), want: []string{"bass"}},
	}
	for _, step := range steps {
		step.does()
		if got, _ := job.who(step.inputs, step.inside); !slices.Equal(got, step.want) {
			t.Errorf("%s: heard %v, want %v", step.name, got, step.want)
		}
	}
}
