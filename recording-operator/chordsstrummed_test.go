package main

import (
	"encoding/binary"
	"encoding/json"
	"math/rand/v2"
	"testing"
	"time"
)

// Somebody strums Am, F, C, and G. When the name of a chord comes, the line keeps the one before it.
func TestTheLineKeepsTheChordBeforeAStrum(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("this only computes, for some seconds")
	}
	const rate, block = 48000, 48000 / blocksPerSecond
	chance, sound := rand.New(rand.NewPCG(3, 2)), make([]float64, 9*rate)
	for bar, notes := range [][]float64{{45, 52, 57, 60, 64}, {41, 48, 53, 57, 60, 65}, {48, 52, 55, 60, 64}, {43, 47, 50, 55, 59, 67}} {
		for place, note := range notes {
			from := rate/2 + bar*2*rate + place*rate/100
			plucked(sound[from:rate/2+(bar+1)*2*rate], note, rate, chance)
		}
	}
	program := newChordsProgram(t.Context(), tunerWish{inputs: []chordsInput{{"guitar", []int{1}, false}}}, audioAccess{}, nil, func(string) {})
	began, format := time.Unix(1_000_000, 0), waveFormat{rate, 1}
	program.atOnce.take(0, began)
	hears := &program.inputs[0].sound
	hears.open(format, []int{1}, began)
	feed := &chordFeed{}
	for now := began; len(sound) >= block; sound = sound[block:] {
		now = now.Add(time.Second / blocksPerSecond)
		var samples []byte
		for _, value := range sound[:block] {
			samples = binary.LittleEndian.AppendUint16(samples, uint16(int16(value*32767)))
		}
		if err := hears.hear(samples, now); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(program.state(now))
		line, err := readChordLine(body)
		if err != nil {
			t.Fatal(err)
		}
		feed.hear(line, now)
		if drawn := feed.take().of("guitar").line(facts{now: now}); drawn != nil && now.Sub(began) > 3*time.Second/2 {
			if before, last := drawn.Bars[pastOnLine-1], drawn.Bars[pastOnLine]; len(before) == 0 && len(last) > 0 && last[0] != "Am" {
				t.Errorf("%v after the start, the line is %v, without the chord before %s", now.Sub(began), drawn.Bars, last[0])
			}
		}
	}
}
