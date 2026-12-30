package main

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// played feeds a beat from a clock with an even tempo.
type played struct {
	beat
	now     time.Time
	changes int
}

func (p *played) hear(messages ...[]byte) (last news) {
	for _, message := range messages {
		last = p.receive(message, p.now)
		if last.changed {
			p.changes++
		}
	}
	return last
}

// ticks sends ticks, and returns after which ones the bar was in its
// middle.
func (p *played) ticks(count int, tempo float64) (middles []int) {
	for at := range count {
		if p.hear([]byte{timingClock}).middle {
			middles = append(middles, at+1)
		}
		p.now = p.now.Add(time.Duration(float64(time.Minute) / tempo / ticksPerNote))
	}
	return middles
}

// The bytes are of the MIDI 1.0 specification: a Time Signature of 6/8
// has 6 beats, the unit 2 to the third, and a click every 12 ticks.
func TestTheMessagesOfAClock(t *testing.T) {
	cases := []struct {
		name string
		got  []byte
		want string
	}{
		{"4/4", timeSignature(meter{4, 4}), "f07f7f03020404021808f7"},
		{"6/8", timeSignature(meter{6, 8}), "f07f7f03020406030c08f7"},
		{"the first bar", barMarker(1), "f07f7f03010100f7"},
		{"the bar 200", barMarker(200), "f07f7f03014801f7"},
		{"the last bar of a count-in", barMarker(0), "f07f7f03010000f7"},
		{"the one before it", barMarker(-1), "f07f7f03017f7ff7"},
	}
	for _, c := range cases {
		if got := hex.EncodeToString(c.got); got != c.want {
			t.Errorf("%s is %s, want %s", c.name, got, c.want)
		}
	}
}

func TestABeatHasATempoAndAMeter(t *testing.T) {
	p := &played{now: time.Unix(0, 0)}
	p.hear(timeSignature(meter{3, 4}), []byte{clockStart})
	p.ticks(ticksPerNote+1, 120)
	if !p.running || p.tempo != 120 || p.meter != (meter{3, 4}) {
		t.Errorf("after a quarter note, the beat is %+v, want 120 in 3/4", p.beat)
	}
	p.ticks(20*ticksPerNote, 93.4)
	if p.tempo != 93.5 {
		t.Errorf("the tempo is %v, want 93.5", p.tempo)
	}
	p.hear([]byte{clockStop})
	if p.running || p.tempo != 93.5 || p.meter != (meter{3, 4}) {
		t.Errorf("after the end, the beat is %+v, want the last tempo and meter", p.beat)
	}
}

// 120.25 is between two steps, and the tempo of a real clock moves a
// little around it.
func TestATempoBetweenTwoStepsStays(t *testing.T) {
	p := &played{now: time.Unix(0, 0)}
	p.hear([]byte{clockStart})
	for range 50 {
		p.ticks(tempoTicks, 120.2)
		p.ticks(tempoTicks, 120.3)
	}
	if p.changes > 2 { // the start, and the first tempo
		t.Errorf("the status changed %d times, want 2", p.changes)
	}
}

func TestWhatStartsAClock(t *testing.T) {
	cases := []struct {
		name    string
		sent    []byte
		running bool
	}{
		{"Start", []byte{0xfa}, true},
		{"Continue", []byte{0xfb}, true},
		{"a Bar Marker", barMarker(12), true},
		{"a count-in", barMarker(-1), true},
		{"a Bar Marker of a song that stands", barMarker(-8192), false},
		{"a tick alone", []byte{0xf8}, false},
		{"another SysEx message", []byte{0xf0, 0x7f, 0x7f, 4, 1, 0, 64, 0xf7}, false},
		{"a Time Signature", timeSignature(meter{4, 4}), false},
		{"nothing", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &played{now: time.Unix(0, 0)}
			p.hear(c.sent)
			if p.running != c.running {
				t.Errorf("running is %t, want %t", p.running, c.running)
			}
		})
	}
}

func TestAMeterOfTheNextBarWaitsForIt(t *testing.T) {
	p := &played{now: time.Unix(0, 0)}
	p.hear(timeSignature(meter{4, 4}), barMarker(1))
	next := timeSignature(meter{7, 8})
	next[4] = 0x42
	if told := p.hear(next); told.changed || p.meter != (meter{4, 4}) {
		t.Errorf("the meter is %+v before the bar", p.meter)
	}
	if told := p.hear(barMarker(2)); !told.changed || !told.bar || p.meter != (meter{7, 8}) {
		t.Errorf("the bar told %+v with the meter %+v, want 7/8", told, p.meter)
	}
}

// The middle is far from both lines of the bar, also in a short one.
func TestTheMiddleOfABar(t *testing.T) {
	cases := []struct {
		meter  meter
		middle int
	}{{meter{4, 4}, 12}, {meter{6, 8}, 12}, {meter{1, 8}, 6}}
	for _, c := range cases {
		p := &played{now: time.Unix(0, 0)}
		p.hear(timeSignature(c.meter), barMarker(1))
		if got := p.ticks(c.meter.ticks(), 120); len(got) != 1 || got[0] != c.middle {
			t.Errorf("%+v has its middle at the ticks %v, want %d", c.meter, got, c.middle)
		}
	}
}

// The next tick can be half a second late, and a slow clock doesn't get much
// longer than that.
func TestAClockWithNoTicksIsGone(t *testing.T) {
	cases := []struct {
		tempo float64
		over  time.Duration // after the last tick
	}{{100, 525 * time.Millisecond}, {250, 510 * time.Millisecond}, {25, 600 * time.Millisecond}, {6, 600 * time.Millisecond}}
	for _, c := range cases {
		p := &played{now: time.Unix(0, 0)}
		p.hear([]byte{clockStart})
		p.ticks(3, c.tempo)
		over := p.last.Add(c.over)
		if p.gone(over.Add(-time.Millisecond)) || p.gone(over) || p.gone(over.Add(secondLook-1)) || !p.gone(over.Add(secondLook)) || p.running {
			t.Errorf("at %v, the clock isn't gone 10 ms after %v without a tick, on the second look", c.tempo, c.over)
		}
	}
}

// The operator says nothing about a chord loop, and the message is no bar and no meter.
func TestTheChordsOfALoopChangeNoBeat(t *testing.T) {
	list, err := os.ReadFile("clock/testdata/loop-messages.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	p := &played{now: time.Unix(0, 0)}
	p.hear(timeSignature(meter{4, 4}), barMarker(1), []byte{clockStart})
	p.ticks(48, 120)
	before, count := p.beat, 0
	for line := range strings.Lines(string(list)) {
		var example struct{ Bytes string }
		if err := json.Unmarshal([]byte(line), &example); err != nil {
			t.Fatal(err)
		}
		message, err := hex.DecodeString(strings.ReplaceAll(example.Bytes, " ", ""))
		if err != nil {
			t.Fatal(err)
		}
		if got := p.hear(message); got != (news{}) {
			t.Errorf("% x is news: %+v", message, got)
		}
		count++
	}
	if p.beat != before || count == 0 {
		t.Errorf("after %d messages the beat is %+v, want %+v", count, p.beat, before)
	}
}
