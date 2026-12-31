package main

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"
)

// interleave returns the bytes of the channels as an interface sends them.
func interleave(channels ...[]int16) []byte {
	var out []byte
	for frame := range channels[0] {
		for _, channel := range channels {
			out = binary.LittleEndian.AppendUint16(out, uint16(channel[frame]))
		}
	}
	return out
}

// earful is what an ear said about each block of a sound.
type earful struct {
	pitches [][]float64
	plays   []bool
}

// listens gives an ear with one channel for each tone some seconds of sound.
func listens(seconds float64, tones ...tone) earful {
	samples := int(seconds * testRate)
	var channels [][]int16
	var numbers []int
	for index, each := range tones {
		channels = append(channels, render(samples, 0, each))
		numbers = append(numbers, index+1)
	}
	ear := newTunerEar(waveFormat{rate: testRate, channels: len(tones)}, numbers)
	sound := interleave(channels...)
	var heard earful
	for size := (waveFormat{testRate, len(tones)}).bytesOf(testRate / blocksPerSecond); len(sound) >= size; sound = sound[size:] {
		pitches, plays := ear.hear(sound[:size])
		heard.pitches, heard.plays = append(heard.pitches, pitches), append(heard.plays, plays)
	}
	return heard
}

// share returns how much of the time a channel showed a pitch near hertz,
// after the first half second.
func (e earful) share(channel int, hertz float64) float64 {
	count := 0
	later := e.pitches[blocksPerSecond/2:]
	for _, pitches := range later {
		if pitches[channel] > 0 && apart(pitches[channel], hertz) < 50 {
			count++
		}
	}
	return float64(count) / float64(len(later))
}

func quiet(sound tone, by float64) tone {
	return func(seconds float64) float64 { return math.Pow(10, -by/20) * sound(seconds) }
}

func steady(float64) float64 { return 0 }

func TestWhichChannelsShowAPitch(t *testing.T) {
	t.Parallel()
	trumpet, third, bass := func() tone { return wind(466.16, -20, steady) }, func() tone { return wind(587.33, -22, steady) }, sine(98, -24)
	cases := []struct {
		name     string
		channels []tone
		// want is the pitch that each channel shows all the time, or zero for
		// one that never has any.
		want []float64
	}{
		{"two players", []tone{trumpet(), third()}, []float64{466.16, 587.33}},
		{"a microphone that also hears the trumpet", []tone{quiet(trumpet(), 12), trumpet()}, []float64{0, 466.16}},
		{"an octave of a louder channel", []tone{trumpet(), wind(233.08, -30, steady)}, []float64{466.16, 0}},
		{"the fourth player", []tone{trumpet(), third(), bass, sine(349.23, -40)}, []float64{466.16, 587.33, 98, 0}},
		{"a channel below the threshold", []tone{sine(440, quietestNote-6)}, []float64{0}},
		{"an interface with a constant offset", []tone{func(float64) float64 { return 0.3 }, trumpet()}, []float64{0, 466.16}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			heard := listens(1, c.channels...)
			for channel, hertz := range c.want {
				for block, pitches := range heard.pitches[blocksPerSecond/2:] {
					if got := pitches[channel]; (got == 0) != (hertz == 0) || hertz > 0 && apart(got, hertz) > 2 {
						t.Fatalf("channel %d has the pitch %.2f in block %d, want %.2f", channel, got, block, hertz)
					}
				}
			}
		})
	}
}

// Two microphones on one trumpet are almost as loud, and the page must not
// jump from one to the other.
// The strings of a chord have a common pitch that nobody plays. A low note of a trumpet is weak
// in its own pitch, and it's still that note.
func TestThePitchOfAChordIsNoNote(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		sound tone
		want  bool
	}{
		"C, E, and G": {func(seconds float64) float64 {
			return sine(261.63, -20)(seconds) + sine(329.63, -20)(seconds) + sine(392, -20)(seconds)
		}, true},
		"a power chord": {func(seconds float64) float64 {
			return sine(110, -20)(seconds) + sine(220, -26)(seconds) + sine(164.81, -20)(seconds) + sine(329.63, -26)(seconds)
		}, true},
		"one string": {func(seconds float64) float64 {
			return sine(110, -20)(seconds) + sine(220, -20)(seconds) + sine(330, -26)(seconds)
		}, false},
		"a low trumpet":  {wind(165, -20, steady), false},
		"a high whistle": {sine(1567.98, -20), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ear := newTunerEar(waveFormat{rate: testRate, channels: 1}, []int{1})
			sound := interleave(render(testRate, 0, c.sound))
			pitches := []float64(nil)
			for size := (waveFormat{testRate, 1}).bytesOf(testRate / blocksPerSecond); len(sound) >= size; sound = sound[size:] {
				pitches, _ = ear.hear(sound[:size])
			}
			if pitches[0] == 0 {
				t.Fatal("the tuner has no pitch, so this says nothing")
			}
			if got := ear.several()[0]; got != c.want {
				t.Errorf("the pitch of %.1f Hz is the one of a chord: %t, want %t", pitches[0], got, c.want)
			}
		})
	}
}

func TestTwoLoudChannelsDontTakeTurns(t *testing.T) {
	t.Parallel()
	sways := func(turn float64) tone {
		sound := wind(466.16, -20, steady)
		return func(seconds float64) float64 {
			return sound(seconds) * math.Pow(10, 1.5*math.Sin(2*math.Pi*seconds+turn)/20)
		}
	}
	heard := listens(2, sways(0), sways(math.Pi))
	first, second := heard.share(0, 466.16), heard.share(1, 466.16)
	if math.Abs(first-second) != 1 {
		t.Errorf("one shows the pitch for %.0f%% of the time and the other for %.0f%%, want one of them all the time", 100*first, 100*second)
	}
}

// The room still has the last note when the player goes on to the next one.
func TestTheEchoOfTheLastNoteIsNoPlayer(t *testing.T) {
	t.Parallel()
	low, high := wind(392, -20, steady), wind(466.16, -20, steady)
	melody := func(seconds float64) float64 {
		if seconds < 1 {
			return low(seconds)
		}
		return high(seconds)
	}
	echo := quiet(func(seconds float64) float64 { return melody(max(0, seconds-0.12)) }, 14)
	low, high = wind(392, -20, steady), wind(466.16, -20, steady)
	for block, pitches := range listens(2, melody, echo).pitches {
		if pitches[1] != 0 {
			t.Errorf("the other microphone has the pitch %.2f in block %d, want none", pitches[1], block)
		}
	}
}

func TestWhoPlays(t *testing.T) {
	t.Parallel()
	chance := rand.New(rand.NewPCG(5, 26))
	// A voice goes up and down by several semitones, with a breath.
	voice := func() tone {
		sound := wind(150, -20, func(seconds float64) float64 { return 350 * math.Sin(2*math.Pi*0.9*seconds) })
		return func(seconds float64) float64 {
			if math.Mod(seconds, 0.6) > 0.45 {
				return 0
			}
			return sound(seconds)
		}
	}
	cases := []struct {
		name  string
		sound tone
		plays bool
	}{
		{"a long note", wind(466.16, -20, steady), true},
		{"a long note with a vibrato", wind(466.16, -20, vibrato(40)), true},
		{"a string", pluck(82.41, -20, -10, chance), true},
		{"a voice", voice(), false},
		{"noise", noise(-20, chance), false},
		{"a note that is far away", wind(466.16, soundStarts-3, steady), false},
		{"short notes", func() tone {
			low, high := sine(392, -20), sine(523.25, -20)
			return func(seconds float64) float64 {
				if math.Mod(seconds, 0.6) < 0.3 {
					return low(seconds)
				}
				return high(seconds)
			}
		}(), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			first := -1
			for block, plays := range listens(2, c.sound).plays {
				if plays && first < 0 {
					first = block
				}
			}
			if (first >= 0) != c.plays || first >= 0 && first < blocksPerSecond/2 {
				t.Errorf("the first block that says so is %d, want one after half a second: %v", first, c.plays)
			}
		})
	}
}

// Somebody who turns a peg looks at the number while it moves.
func TestTheTrackFollowsAPeg(t *testing.T) {
	t.Parallel()
	var calm, turning pitchTrack
	for block := range 40 {
		jitter := 0.5 * float64(block%2*2-1)
		calm.hear(110 * math.Pow(2, jitter/1200))
		turning.hear(110 * math.Pow(2, float64(block)*4/1200))
		if want := 110 * math.Pow(2, float64(block)*4/1200); block > 0 && apart(turning.hertz, want) > 4 {
			t.Errorf("in block %d the pitch is %.1f cents behind the peg", block, apart(turning.hertz, want))
		}
	}
	if off := apart(calm.hertz, 110); off > 0.3 {
		t.Errorf("a steady string moves by %.2f cents, want less than the 0.5 of the detector", off)
	}
}

// One wrong window, or a short breath, is no change of the note.
func TestTheTrackIgnoresASingleWrongPitch(t *testing.T) {
	t.Parallel()
	var track pitchTrack
	for block, hertz := range []float64{220, 220, 440, 220, 0, 0, 220, 330, 330} {
		track.hear(hertz)
		want := 220.0
		switch block {
		case 0:
			want = 0
		case 8:
			want = 330
		}
		if math.Abs(track.hertz-want) > 0.01 {
			t.Errorf("after block %d the pitch is %.2f, want %.2f", block, track.hertz, want)
		}
	}
	for range pitchHold + 1 {
		track.hear(0)
	}
	if track.hertz != 0 {
		t.Errorf("after the note the pitch is %.2f, want none", track.hertz)
	}
}

func BenchmarkEar(b *testing.B) {
	const channels, rate = 18, 48000
	chance := rand.New(rand.NewPCG(5, 26))
	hush := renderAt(rate, rate, 0, noise(-75, chance))
	bass, trumpet, violin := renderAt(rate, rate, 0, pluck(41.2, -20, -10, chance)), renderAt(rate, rate, 0, wind(466.16, -20, vibrato(20))), renderAt(rate, rate, 0, wind(880, -24, vibrato(20)))
	for _, c := range []struct {
		name  string
		plays [][]int16
	}{{"quiet", nil}, {"one plays", [][]int16{trumpet}}, {"three play", [][]int16{trumpet, bass, violin}}} {
		var each [][]int16
		var numbers []int
		for channel := range channels {
			each, numbers = append(each, hush), append(numbers, channel+1)
			if channel < len(c.plays) {
				each[channel] = c.plays[channel]
			}
		}
		sound, size := interleave(each...), waveFormat{rate, channels}.bytesOf(rate/blocksPerSecond)
		b.Run(c.name, func(b *testing.B) {
			ear := newTunerEar(waveFormat{rate, channels}, numbers)
			at := 0
			for b.Loop() {
				ear.hear(sound[at:][:size])
				at = (at + size) % len(sound)
			}
			// Each block is 50 ms of sound.
			b.ReportMetric(float64(b.Elapsed().Microseconds())/float64(b.N)*blocksPerSecond/1e4, "%core")
		})
	}
}
