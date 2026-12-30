package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/midi-operator/drums/midifile"
	"github.com/liken-sh/liken/midi-operator/drums/notation"
)

// preview writes MIDI files of the bass with the drums, so that a person can
// listen to a pattern, and to a hand that comes early or late:
//
//	go test ./bass -run TestPreview -preview <directory>
var preview = flag.String("preview", "", "a directory for MIDI files of each pattern under a progression")

// aTune has a chord for each bar, as somebody plays it with the hand in one
// place: C, A minor, F, G, C, E minor, D minor 7, and G7.
var aTune = [][]byte{
	{60, 64, 67}, {60, 64, 69}, {60, 65, 69}, {59, 62, 67},
	{60, 64, 67}, {59, 64, 67}, {60, 62, 65, 69}, {59, 62, 65, 67},
}

// aMelody has four notes above each chord of aTune. Each one goes up a little
// after the next one went down. With the chord, many of them have the name of
// another one.
var aMelody = [][]byte{
	{74, 76, 79, 71}, {79, 76, 74, 72}, {77, 74, 76, 72}, {74, 76, 69, 71},
	{79, 81, 83, 81}, {79, 76, 74, 71}, {77, 76, 74, 72}, {74, 76, 77, 71},
}

func TestPreview(t *testing.T) {
	if *preview == "" {
		t.Skip("-preview names no directory")
	}
	patterns, err := loadPatterns("patterns")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range patterns {
		hands, three := []time.Duration{0}, false
		if p.name == "straight-eighths" || p.name == "texas-shuffle" || p.name == "cross-stick-ballad" {
			hands, three = []time.Duration{0, -40 * time.Millisecond, 40 * time.Millisecond}, true
		}
		for _, hand := range hands {
			name := fmt.Sprintf("%03d-%s", p.program, p.name)
			if three {
				name += map[time.Duration]string{0: "-on-time", -40 * time.Millisecond: "-40-ms-early", 40 * time.Millisecond: "-40-ms-late"}[hand]
			}
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { writePreview(t, p, hand, nil, name) })
			})
		}
		if three {
			name := fmt.Sprintf("%03d-%s-with-a-melody", p.program, p.name)
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { writePreview(t, p, 0, aMelody, name) })
			})
		}
	}
}

func writePreview(t *testing.T, p pattern, hand time.Duration, melody [][]byte, name string) {
	r := newRoom(t, []pattern{p}, 0)
	r.interval = time.Minute / time.Duration(24*p.quarterNotesPerMinute)
	bar := time.Duration(96*p.beats/p.unit) * r.interval
	quarter := 24 * r.interval
	const channelOfTheHand = 0
	file := midifile.File{
		TicksPerQuarterNote: 960, QuarterNotesPerMinute: float64(p.quarterNotesPerMinute),
		Beats: p.beats, Unit: p.unit, Length: (len(aTune) + 1) * 3840 * p.beats / p.unit,
	}
	ticks := func(at time.Duration) int { return int(at * 960 / quarter) }
	for i, keys := range aTune {
		// The fingers land in 12 ms, and the last one is on time.
		start, end := time.Duration(i+1)*bar+hand, time.Duration(i+2)*bar+hand-60*time.Millisecond
		for finger, key := range keys {
			down := start - 12*time.Millisecond*time.Duration(len(keys)-1-finger)/time.Duration(len(keys)-1)
			r.press(down, key)
			file.Notes = append(file.Notes, midifile.Note{Start: ticks(down), Length: ticks(end - down), Channel: channelOfTheHand, Key: key, Velocity: 80})
		}
		r.lift(end, keys...)
		if melody == nil {
			continue
		}
		for j, key := range melody[i] {
			down := start + time.Duration(j)*bar/time.Duration(len(melody[i]))
			up := min(end, down+bar/time.Duration(len(melody[i]))+30*time.Millisecond)
			r.press(down, key)
			r.lift(up, key)
			file.Notes = append(file.Notes, midifile.Note{Start: ticks(down), Length: ticks(up - down), Channel: channelOfTheHand, Key: key, Velocity: 100})
		}
	}
	r.bars(0, len(aTune), p.beats, p.unit)
	r.close()
	for i, m := range r.heard {
		if m.velocity > 0 {
			file.Notes = append(file.Notes, midifile.Note{Start: ticks(m.at), Length: ticks(r.heard[i+1].at - m.at), Channel: 1, Key: m.key, Velocity: m.velocity})
		}
	}
	text, err := os.ReadFile(filepath.Join("../drums/patterns", p.style, fmt.Sprintf("%03d-%s.txt", p.program, p.name)))
	if err != nil {
		t.Fatal(err)
	}
	drums, err := notation.Parse(string(text))
	if err != nil {
		t.Fatal(err)
	}
	for i := range len(aTune) {
		for _, note := range drums.Notes {
			if note.Start/drums.BarLength() == i%drums.Bars() {
				note.Start = 2 * (note.Start%drums.BarLength() + (i+1)*drums.BarLength())
				note.Length *= 2
				file.Notes = append(file.Notes, note)
			}
		}
	}
	slices.SortStableFunc(file.Notes, func(a, b midifile.Note) int { return a.Start - b.Start })
	target := filepath.Join(*preview, p.style, name+".mid")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, file.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
