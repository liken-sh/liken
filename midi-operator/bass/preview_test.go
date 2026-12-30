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
// listen to a pattern, to a hand that comes early or late, and to a chord loop:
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

// loops go around until eight bars are over.
var loops = map[string]song{
	"on-a-loop":                {1, []string{"Am", "F", "C", "G"}},
	"with-two-chords-in-a-bar": {1, []string{"G C", "D C"}},
}

func TestPreviewOfALoop(t *testing.T) {
	if *preview == "" {
		t.Skip("-preview names no directory")
	}
	for _, p := range ourPatterns(t) {
		for end, loop := range loops {
			name := fmt.Sprintf("%03d-%s-%s", p.program, p.name, end)
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { writePreviewOfALoop(t, p, loop, name) })
			})
		}
	}
}

func writePreviewOfALoop(t *testing.T, p pattern, loop song, name string) {
	const bars = 8
	r := aloneRoom(t, []pattern{p})
	r.interval = time.Minute / time.Duration(24*p.quarterNotesPerMinute)
	r.loop(loop, 0, bars, p.beats, p.unit)
	r.close()
	file := newPreview(p, bars)
	file.addBass(r)
	file.addDrums(t, p, func(bar, bars int) int { return loop.at(t, bar, p.beats).PatternBar(bars) })
	beat := 3840 / p.unit
	for bar := 1; bar <= bars; bar++ {
		chords := loop.at(t, bar, p.beats).Chords
		for i, each := range chords {
			if each.Beat == 0 {
				continue
			}
			end := p.beats
			if i == 0 && chords[1].Beat != 0 {
				end = chords[1].Beat - 1
			}
			for _, interval := range []int{0, each.Third, each.Fifth} {
				start := (bar*p.beats + each.Beat - 1) * beat
				key := byte(57 + (each.Root+interval+3)%12) // from the A below middle C
				file.Notes = append(file.Notes, midifile.Note{Start: start, Length: (end-each.Beat+1)*beat - beat/8, Channel: channelOfTheHand, Key: key, Velocity: 70})
			}
		}
	}
	file.write(t, p.style, name)
}

const channelOfTheHand = 0

// A previewFile has an empty bar before the others.
type previewFile struct {
	midifile.File
	quarter time.Duration
}

func newPreview(p pattern, bars int) *previewFile {
	return &previewFile{midifile.File{
		TicksPerQuarterNote: 960, QuarterNotesPerMinute: float64(p.quarterNotesPerMinute),
		Beats: p.beats, Unit: p.unit, Length: (bars + 1) * 3840 * p.beats / p.unit,
	}, 24 * (time.Minute / time.Duration(24*p.quarterNotesPerMinute))}
}

func (f *previewFile) ticks(at time.Duration) int { return int(at * 960 / f.quarter) }

func (f *previewFile) addBass(r *room) {
	for i, m := range r.heard {
		if m.velocity > 0 {
			f.Notes = append(f.Notes, midifile.Note{Start: f.ticks(m.at), Length: f.ticks(r.heard[i+1].at - m.at), Channel: 1, Key: m.key, Velocity: m.velocity})
		}
	}
}

// addDrums adds the drum pattern with the name of p. barOf says which of its bars
// plays, from 0, and gets how many it has.
func (f *previewFile) addDrums(t *testing.T, p pattern, barOf func(bar, bars int) int) {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("../drums/patterns", p.style, fmt.Sprintf("%03d-%s.txt", p.program, p.name)))
	if err != nil {
		t.Fatal(err)
	}
	drums, err := notation.Parse(string(text))
	if err != nil {
		t.Fatal(err)
	}
	for bar := 1; bar < f.Length/(2*drums.BarLength()); bar++ {
		for _, note := range drums.Notes {
			if note.Start/drums.BarLength() == barOf(bar, drums.Bars()) {
				note.Start = 2 * (note.Start%drums.BarLength() + bar*drums.BarLength())
				note.Length *= 2
				f.Notes = append(f.Notes, note)
			}
		}
	}
}

func (f *previewFile) write(t *testing.T, style, name string) {
	t.Helper()
	slices.SortStableFunc(f.Notes, func(a, b midifile.Note) int { return a.Start - b.Start })
	target := filepath.Join(*preview, style, name+".mid")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, f.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writePreview(t *testing.T, p pattern, hand time.Duration, melody [][]byte, name string) {
	r := newRoom(t, []pattern{p}, 0)
	r.interval = time.Minute / time.Duration(24*p.quarterNotesPerMinute)
	bar := time.Duration(96*p.beats/p.unit) * r.interval
	file := newPreview(p, len(aTune))
	for i, keys := range aTune {
		// The fingers land in 12 ms, and the last one is on time.
		start, end := time.Duration(i+1)*bar+hand, time.Duration(i+2)*bar+hand-60*time.Millisecond
		for finger, key := range keys {
			down := start - 12*time.Millisecond*time.Duration(len(keys)-1-finger)/time.Duration(len(keys)-1)
			r.press(down, key)
			file.Notes = append(file.Notes, midifile.Note{Start: file.ticks(down), Length: file.ticks(end - down), Channel: channelOfTheHand, Key: key, Velocity: 80})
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
			file.Notes = append(file.Notes, midifile.Note{Start: file.ticks(down), Length: file.ticks(up - down), Channel: channelOfTheHand, Key: key, Velocity: 100})
		}
	}
	r.bars(0, len(aTune), p.beats, p.unit)
	r.close()
	file.addBass(r)
	file.addDrums(t, p, func(bar, bars int) int { return (bar - 1) % bars })
	file.write(t, p.style, name)
}
