package chordear

import "math"

// song has as many seconds of a song that nobody wrote, at earRate, and its chords.
func (b *band) song(seconds float64) ([]float32, []played) {
	samples := int(seconds * earRate)
	beat := 60 / b.uniform(66, 170)
	key := b.IntN(12)
	kind := pick(b, "acoustic", "electric", "distorted", "organ", "piano", "both", "picked")
	strums := pick(b, 1, 2, 2, 4) // in a beat
	rich, walks := b.uniform(0, 0.6), b.Float64() < 0.25
	hasBass, hasDrums, hasVoice := b.Float64() < 0.85, b.Float64() < 0.75, b.Float64() < 0.6
	often := usual
	if b.Float64() < 0.45 { // a song with more minor chords
		for chord := 12; chord < chords; chord++ {
			often[chord] *= 2.2
		}
	}
	ring, bright, drive := b.uniform(0.99, 0.998), b.uniform(0.3, 0.8), b.uniform(3, 20)

	chordsPart, bassPart := make([]float64, samples), make([]float64, samples)
	voicePart, drumPart := make([]float64, samples), make([]float64, samples)
	var list []played
	inKey := -1
	for at := 0.0; at < seconds; {
		for before := inKey; inKey == before; {
			inKey = b.weighted(often[:])
		}
		root := (inKey%12 + key) % 12
		beats := 4 * pick(b, 0.5, 1, 1, 1, 2)
		list = append(list, played{root + inKey/12*12, at, at + beats*beat})
		steps := b.notesOf(inKey, rich)
		hand := b.keys(root, steps)
		if kind != "organ" && kind != "piano" {
			if kind != "both" && b.Float64() < 0.35 {
				steps = []int{0, 7} // Rock guitars often leave out the third.
			}
			hand = b.grip(root, steps)
		}
		step := 1 / float64(strums)
		if kind == "organ" {
			step = beats
		}
		for n, on := 0, 0.0; on < beats; n, on = n+1, on+step {
			if kind != "organ" && on != math.Floor(on) && b.Float64() < 0.35 {
				continue
			}
			length := (step + 0.15) * beat
			now := hand
			if kind == "picked" {
				now, length = hand[n%len(hand):][:1], 1.6*beat
			}
			strum := make([]float64, int(length*earRate))
			for i, note := range now {
				late := i * earRate / 125
				if late >= len(strum) {
					break
				}
				var sound []float64
				off := float64(note) + b.NormFloat64()*0.03
				switch kind {
				case "organ":
					sound = b.partials(off, len(strum), organ, 0, 0)
				case "piano":
					sound = b.partials(off, len(strum), piano, 1.5, 0)
				default:
					sound = b.pluck(off, len(strum)-late, ring, bright)
				}
				add(strum, sound, late, b.uniform(0.6, 1))
			}
			if kind == "distorted" {
				loud := loudness(strum) * 4
				for i := range strum {
					strum[i] = math.Tanh(strum[i]/loud*drive) * 0.7
				}
			}
			add(chordsPart, strum, int((at+on*beat)*earRate), 1)
		}
		if kind == "both" {
			for _, note := range b.keys(root, steps) {
				add(chordsPart, b.partials(float64(note), int(beats*beat*earRate), reed, 0, 0), int(at*earRate), 0.5)
			}
		}
		third := 4 - inKey/12
		for on := 0.0; hasBass && on < beats; on++ {
			if b.Float64() < 0.15 {
				continue
			}
			note := deep(root)
			switch {
			case on == 0:
			case walks:
				note += pick(b, 0, third, 7, 2, 5, 10, -2)
			default:
				note += pick(b, 0, 0, 0, 0, 7, -5, 12)
			}
			add(bassPart, b.pluck(float64(note), int(beat*1.05*earRate), 0.997, 0.35), int((at+on*beat)*earRate), 1)
		}
		for on := 0.0; hasVoice && on < beats; {
			length := pick(b, 0.5, 1, 1, 2)
			if b.Float64() < 0.75 {
				note := 60 + root + pick(b, 0, third, 7)
				if b.Float64() < 0.4 {
					note = 60 + key + pick(b, 0, 2, 4, 7, 9, 12, 5, 11)
				}
				off := float64(note) + b.NormFloat64()*0.15
				add(voicePart, b.partials(off, int(length*beat*0.95*earRate), voice, 0.1, 0.05), int((at+on*beat)*earRate), 1)
			}
			on += length
		}
		at += beats * beat
	}
	if hasDrums {
		b.drums(drumPart, beat)
	}
	return b.mix(chordsPart, bassPart, voicePart, drumPart), list
}

func (b *band) drums(out []float64, beat float64) {
	for half := range int(float64(len(out)) / earRate / beat * 2) {
		hit := make([]float64, earRate*15/100)
		for i := range hit {
			at := float64(i) / earRate
			if half%2 == 1 || half%4 == 0 {
				hit[i] += 0.35 * b.NormFloat64() * math.Exp(-at/0.02)
			}
			switch half % 4 {
			case 0:
				hit[i] += 1.6 * math.Sin(2*math.Pi*55*at+8*math.Exp(-at/0.02)) * math.Exp(-at/0.05)
			case 2:
				hit[i] += b.NormFloat64() * math.Exp(-at/0.05)
			}
		}
		add(out, hit, int(float64(half)*beat/2*earRate), 1)
	}
}

// mix puts the parts together as records are: each one at its loudness, in a room, with some
// noise, and often pressed until it distorts.
func (b *band) mix(hands, bass, voice, drums []float64) []float32 {
	out := make([]float64, len(hands))
	dry := make([]float64, len(hands)) // A bass has no room around it.
	for _, part := range []struct {
		sound      []float64
		loud, room float64
	}{{hands, 1, 1}, {bass, b.uniform(0.4, 1.3), 0}, {voice, b.uniform(0.3, 1.3), 1}, {drums, b.uniform(0.3, 1.1), 1}} {
		if level := loudness(part.sound); level > 1e-6 {
			add(out, part.sound, 0, part.loud/level)
			add(dry, part.sound, 0, part.loud/level*part.room)
		}
	}
	level := loudness(out)
	if b.Float64() < 0.8 {
		wet := b.room(dry, b.uniform(0.25, 1.2))
		add(out, wet, 0, level*b.uniform(0.1, 0.5)/loudness(wet))
	}
	noise := level * math.Pow(10, -b.uniform(15, 45)/20)
	var low float64
	soft, tone := 1-math.Exp(-2*math.Pi*b.uniform(150, 900)/earRate), b.uniform(-0.6, 1)
	for i := range out {
		out[i] += b.NormFloat64() * noise
		low += soft * (out[i] - low)
		out[i] += low * tone
	}
	press := 0.0
	if b.Float64() < 0.5 {
		press = b.uniform(0.2, 0.6) / loudness(out)
	}
	var most float64
	for i := range out {
		if press > 0 {
			out[i] = math.Tanh(out[i] * press)
		}
		most = max(most, math.Abs(out[i]))
	}
	sound := make([]float32, len(out))
	for i := range out {
		sound[i] = float32(out[i] / most * 0.8)
	}
	return sound
}

// room is the sound that comes back from walls, which falls by 60 dB in these seconds.
func (b *band) room(dry []float64, seconds float64) []float64 {
	out := make([]float64, len(dry))
	for _, delay := range []int{353, 389, 443, 491, 541, 607} {
		back := math.Pow(10, -3*float64(delay)/earRate/seconds)
		line := make([]float64, delay)
		var low float64
		for i, value := range dry {
			at := i % delay
			low += 0.6 * (line[at] - low)
			out[i] += line[at]
			line[at] = value + low*back
		}
	}
	return out
}
