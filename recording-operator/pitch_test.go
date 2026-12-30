package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// testRate is the sample rate of most tests. Interfaces have 48 kHz, but a
// test with that much sound takes long, and the detector brings every rate
// down to about 8 kHz first.
const testRate = 16000

// tone is one string, or another sound, as a sum of partials.
type tone func(seconds float64) float64

// pluck returns a string that somebody plucked before the first sample. Its
// partials die away, the higher ones sooner, and they are a little sharp.
func pluck(hertz, level, fundamental float64, chance *rand.Rand) tone {
	const stiffness = 0.0001
	type wave struct{ amplitude, turn, phase, fall float64 }
	var waves []wave
	peak := 0.0
	for number := 1.0; number <= 12 && number*hertz < 6000; number++ {
		amplitude := math.Abs(math.Sin(number*math.Pi*0.17)) / number
		if number == 1 {
			amplitude *= math.Pow(10, fundamental/20)
		}
		peak += amplitude * amplitude / 2
		waves = append(waves, wave{amplitude, 2 * math.Pi * number * hertz * math.Sqrt((1+stiffness*number*number)/(1+stiffness)), 2 * math.Pi * chance.Float64(), 0.8 + 0.5*number})
	}
	scale := math.Pow(10, level/20) / math.Sqrt(peak)
	return func(seconds float64) float64 {
		sum := 0.0
		for _, each := range waves {
			sum += each.amplitude * math.Exp(-each.fall*seconds) * math.Sin(each.turn*seconds+each.phase)
		}
		return scale * sum
	}
}

func sine(hertz, level float64) tone {
	amplitude := math.Sqrt2 * math.Pow(10, level/20)
	return func(seconds float64) float64 { return amplitude * math.Sin(2*math.Pi*hertz*seconds+0.7) }
}

func noise(level float64, chance *rand.Rand) tone {
	amplitude := math.Pow(10, level/20)
	return func(float64) float64 { return amplitude * chance.NormFloat64() }
}

func render(samples int, from float64, tones ...tone) []int16 {
	return renderAt(testRate, samples, from, tones...)
}

func renderAt(rate, samples int, from float64, tones ...tone) []int16 {
	out := make([]int16, samples)
	for index := range out {
		sum := 0.0
		for _, each := range tones {
			sum += each(from + float64(index)/float64(rate))
		}
		out[index] = int16(max(-32768, min(32767, math.Round(32768*sum))))
	}
	return out
}

// wind returns a long note of a trumpet. Its fundamental is weak on a low
// note, because the bell passes on what is near 1 kHz. bend is how many cents
// the pitch is off at a time.
func wind(hertz, level float64, bend func(seconds float64) float64) tone {
	phase, last := 0.0, math.Inf(-1)
	var amplitudes []float64
	power := 0.0
	for number := 1.0; number <= 16 && number*hertz < 12000; number++ {
		amplitude := 1 / (1 + math.Pow(number*hertz/1100-1, 2)*3)
		amplitudes = append(amplitudes, amplitude)
		power += amplitude * amplitude / 2
	}
	scale := math.Pow(10, level/20) / math.Sqrt(power)
	return func(seconds float64) float64 {
		if !math.IsInf(last, 0) {
			phase += 2 * math.Pi * hertz * math.Pow(2, bend(seconds)/1200) * (seconds - last)
		}
		last = seconds
		sum := 0.0
		for index, amplitude := range amplitudes {
			sum += amplitude * math.Sin(float64(index+1)*phase)
		}
		return scale * sum
	}
}

func vibrato(cents float64) func(float64) float64 {
	return func(seconds float64) float64 { return cents * math.Sin(2*math.Pi*5.5*seconds) }
}

func TestTheDetectorIsExactOnASteadyTone(t *testing.T) {
	t.Parallel()
	d := newPitchDetector(testRate)
	for hertz := 30.87; hertz < 2100; hertz *= 1.09 {
		got, found := d.detect(render(d.window(), 0, sine(hertz, -20)))
		if !found || apart(got, hertz) > 0.1 {
			t.Errorf("%.2f Hz gives %.2f, %v, want the same pitch within 0.1 cents", hertz, got, found)
		}
	}
}

// An interface can have another sample rate than most.
func TestTheDetectorAtOtherRates(t *testing.T) {
	t.Parallel()
	for _, rate := range []int{8000, 32000, 44100, 48000, 96000, 192000} {
		d := newPitchDetector(rate)
		for _, hertz := range []float64{41.2, 440, 1046.5} {
			got, found := d.detect(renderAt(rate, d.window(), 0, sine(hertz, -20)))
			if !found || apart(got, hertz) > 0.5 {
				t.Errorf("%.1f Hz at a rate of %d gives %.2f, %v", hertz, rate, got, found)
			}
		}
	}
}

// The fundamental is up to 20 dB weaker than it would be. Hum of the mains is
// 30 dB below the string, and the string next to it still rings, 12 dB down.
func TestTheDetectorOnStrings(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		hertz, beside float64
		alone, both   float64
	}{
		{"bass B0", 30.87, 41.20, 1, 6}, {"bass E1", 41.20, 55, 1, 4}, {"bass A1", 55, 73.42, 1, 4}, {"bass D2", 73.42, 98, 1, 3}, {"bass G2", 98, 73.42, 1, 3},
		{"guitar E2", 82.41, 110, 1, 3}, {"guitar A2", 110, 146.83, 1, 3}, {"guitar D3", 146.83, 196, 1, 3}, {"guitar G3", 196, 246.94, 1, 3},
		{"guitar B3", 246.94, 329.63, 1, 3}, {"guitar E4", 329.63, 246.94, 1, 3}, {"guitar E6", 1318.51, 0, 1, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			chance := rand.New(rand.NewPCG(5, 26))
			d := newPitchDetector(testRate)
			worst := [2]float64{}
			for try := range 3 {
				hertz := c.hertz * math.Pow(2, float64(try-1)/60)
				mains, weak := 50+10*float64(try%2), -20*float64(try)/2
				if c.hertz > 400 {
					weak = 0
				}
				sounds := []tone{pluck(hertz, -20, weak, chance), sine(mains, -50), noise(-70, chance)}
				for index, limit := range []float64{c.alone, c.both} {
					got, found := d.detect(render(d.window(), 0.2, sounds...))
					if !found || apart(got, hertz) > limit {
						t.Errorf("%.2f Hz with hum at %.0f Hz and a fundamental of %.0f dB gives %.2f, %v, want it within %.0f cents (another string rings: %v)", hertz, mains, weak, got, found, limit, index == 1)
					}
					worst[index] = max(worst[index], apart(got, hertz))
					if c.beside > 0 {
						sounds = append(sounds, pluck(c.beside, -32, -10, chance))
					}
				}
			}
			t.Logf("%-10s at most %.2f cents off, and %.2f with another string", c.name, worst[0], worst[1])
		})
	}
}

// A player listens to a long note and wants to see each turn of the vibrato.
func TestTheDetectorFollowsAWindPlayer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		hertz float64
	}{{"E3", 164.81}, {"B flat 4", 466.16}, {"C7", 2093}} {
		for _, depth := range []float64{15, 40} {
			t.Run(fmt.Sprintf("%s with a vibrato of %v cents", c.name, depth), func(t *testing.T) {
				d := newPitchDetector(testRate)
				samples := render(3*testRate/4, 0, wind(c.hertz, -20, vibrato(depth)), noise(-55, rand.New(rand.NewPCG(5, 26))))
				limit, worst := 0.2+depth/10, 0.0
				if c.hertz < 200 {
					limit = 0.2 + depth/3
				}
				for end := d.window(); end < len(samples); end += testRate / blocksPerSecond {
					got, found := d.detect(samples[:end])
					now := float64(end)/testRate - d.lookFor(got).seconds(d.rate)/2
					want := c.hertz * math.Pow(2, vibrato(depth)(now)/1200)
					if !found || apart(got, want) > limit {
						t.Errorf("at %.2f s the pitch is %.2f, %v, want %.2f within %.1f cents", now, got, found, want, limit)
					}
					worst = max(worst, apart(got, want))
				}
				t.Logf("at most %.2f cents off", worst)
			})
		}
	}
}

// The screen shows the mean of the last moments, which is wrong when the track
// holds an old pitch during a part of a wide vibrato.
func TestTheTrackFollowsAWideVibrato(t *testing.T) {
	t.Parallel()
	for _, depth := range []float64{15, 40, 70, 100} {
		t.Run(fmt.Sprintf("%v cents", depth), func(t *testing.T) {
			var track pitchTrack
			track.hear(440)
			for block := range 5 * blocksPerSecond {
				want := 440 * math.Pow(2, vibrato(depth)(float64(block)/blocksPerSecond)/1200)
				track.hear(want)
				if off := apart(track.hertz, want); block > 0 && off > smoothBelow {
					t.Fatalf("in block %d the track is %.1f cents off, want at most %v", block, off, smoothBelow)
				}
			}
		})
	}
}

// A mistake of the detector is an octave or a fifth, and comes once.
func TestTheTrackDoubtsALeap(t *testing.T) {
	t.Parallel()
	for _, factor := range []float64{0.5, 1.5, 2} {
		track := pitchTrack{hertz: 440}
		if track.hear(440 * factor); track.hertz != 440 {
			t.Errorf("after one leap to %v the track is at %.1f, want 440", 440*factor, track.hertz)
		}
		if track.hear(440 * factor); track.hertz != 440*factor {
			t.Errorf("after two readings of %v the track is at %.1f", 440*factor, track.hertz)
		}
	}
}

// drum returns a skin whose pitch falls to hertz while it dies away.
func drum(hertz, level, seconds float64) tone {
	return func(at float64) float64 {
		at = math.Mod(at, 0.5)
		return math.Pow(10, level/20) * math.Exp(-at*6.9/seconds) * math.Sin(2*math.Pi*(hertz*at+3*(1-math.Exp(-at*25))))
	}
}

func TestWhatHasNoPitch(t *testing.T) {
	t.Parallel()
	chance := rand.New(rand.NewPCG(5, 26))
	snare := func(at float64) float64 {
		return 0.3 * math.Exp(-math.Mod(at, 0.5)*25) * (chance.NormFloat64() + math.Sin(2*math.Pi*190*at))
	}
	cases := []struct {
		name   string
		sounds []tone
	}{
		{"silence", nil},
		{"noise", []tone{noise(-20, chance)}},
		{"the hum of a pickup in Europe", []tone{sine(50, -46), sine(150, -60), noise(-70, chance)}},
		{"the hum of a pickup in America", []tone{sine(60, -46), sine(180, -60), noise(-70, chance)}},
		{"hum of twice the frequency", []tone{sine(120, -46), noise(-70, chance)}},
		{"the loud hum of an amplifier in Europe", []tone{sine(50, -36), sine(150, -44), noise(-60, chance)}},
		{"the loud hum of an amplifier in America", []tone{sine(60, -36), sine(180, -44), noise(-60, chance)}},
		{"very loud hum of twice the frequency", []tone{sine(100.1, -20), sine(200.2, -30), noise(-60, chance)}},
		{"hum that is mostly 150 Hz", []tone{sine(150, -50), sine(50, -64), noise(-75, chance)}},
		{"hum that is mostly 180 Hz", []tone{sine(180, -50), sine(60, -64), noise(-75, chance)}},
		{"loud hum of only 150 Hz", []tone{sine(149.8, -30), noise(-60, chance)}},
		{"loud hum of only 180 Hz", []tone{sine(180.2, -30), noise(-60, chance)}},
		{"a note that is hardly there", []tone{sine(220, quietestNote-3)}},
		{"a bass drum", []tone{drum(52, -8, 0.3), noise(-60, chance)}},
		{"a snare drum", []tone{snare, noise(-60, chance)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newPitchDetector(testRate)
			var track pitchTrack
			samples := render(testRate, 0, c.sounds...)
			for end := d.window(); end < len(samples); end += testRate / blocksPerSecond {
				hertz, _ := d.detect(samples[:end])
				track.hear(hertz)
				if track.hertz != 0 {
					t.Errorf("after %.2f s the pitch is %.2f, want none", float64(end)/testRate, track.hertz)
				}
			}
		})
	}
	if _, found := newPitchDetector(testRate).detect(make([]int16, 100)); found {
		t.Error("a sound that is too short has a pitch")
	}
}

// seconds returns how much sound a look covers.
func (l look) seconds(rate float64) float64 { return float64(l.length+l.far) / rate }

func BenchmarkDetect(b *testing.B) {
	d := newPitchDetector(testRate)
	for name, each := range map[string]tone{"bass": pluck(41.2, -20, -12, rand.New(rand.NewPCG(1, 2))), "wind": wind(466, -20, vibrato(0)), "noise": noise(-30, rand.New(rand.NewPCG(1, 2)))} {
		samples := render(d.window(), 0, each)
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				d.detect(samples)
			}
		})
	}
}

// The mains hide a few pitches, and no note that somebody tunes to may be one
// of them.
func TestTheMainsHideNoStringInTune(t *testing.T) {
	t.Parallel()
	d := newPitchDetector(testRate)
	strings := []struct {
		name string
		note int
	}{{"E1", 28}, {"G1", 31}, {"A1", 33}, {"B1", 35}, {"D2", 38}, {"E2", 40}, {"G2", 43}, {"A2", 45}, {"B2", 47}, {"D3", 50}, {"G3", 55}}
	for _, reference := range []float64{415, 432, 440, 442} {
		for _, each := range strings {
			for _, off := range []float64{-5, 0, 5} {
				hertz := reference * math.Pow(2, (float64(each.note-69)+off/100)/12)
				if got, found := d.detect(render(d.window(), 0, sine(hertz, -20))); !found || apart(got, hertz) > 0.1 {
					t.Errorf("%s at A4 = %.0f Hz and %+.0f cents is %.2f Hz and gives %.2f, %v", each.name, reference, off, hertz, got, found)
				}
			}
		}
	}
}

// Somebody who tightens a string slowly passes 120 Hz.
func TestAStringOnItsWayThroughTheMains(t *testing.T) {
	t.Parallel()
	const from, speed = 117.0, 20.0 // in hertz, and in cents each second
	rising := func(seconds float64) float64 {
		turns := from * (math.Pow(2, speed*seconds/1200) - 1) * 1200 / (speed * math.Ln2)
		sum := 0.0
		for number := 1.0; number <= 5; number++ {
			sum += 0.1 / number * math.Sin(2*math.Pi*number*turns)
		}
		return sum
	}
	d := newPitchDetector(testRate)
	samples := render(4*testRate, 0, rising)
	var track pitchTrack
	missing, longest := 0, 0
	for end := d.window() + 2*testRate/blocksPerSecond; end < len(samples); end += testRate / blocksPerSecond {
		hertz, _ := d.detect(samples[:end])
		if track.hear(hertz); track.hertz > 0 {
			missing = 0
			continue
		}
		missing++
		longest = max(longest, missing)
	}
	t.Logf("the pitch was away for %d ms", longest*1000/blocksPerSecond)
	if longest > 12 {
		t.Errorf("the pitch was away for %d blocks, want at most 12, which are 0.6 seconds", longest)
	}
}
