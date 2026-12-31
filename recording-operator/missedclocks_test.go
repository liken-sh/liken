package main

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// aBreak is a second of the jam at which the clock of the interface began anew, and how
// many frames the files miss from there on.
type aBreak struct {
	at   float64
	lost int64
}

// brokenJam is what the two programs told in a jam at 120 in 4/4 whose files began at
// second 1.
type brokenJam struct {
	breaks []aBreak
	// ends is the second at which the clock stopped, or 0.
	ends float64
}

func (e brokenJam) changes(until float64) []conductorChange {
	rock := meter(120, 4, 4)
	changes := []conductorChange{changeAt(0, firstStart, 0, 1, rock)}
	for index, each := range e.breaks {
		beats := int(each.at * 2)
		c := changeAt(each.at, firstStart, beats/4, beats%4+1, rock)
		c.NewClock, c.Position = true, uint64(5+900*index)
		changes = append(changes, c)
	}
	if e.ends > 0 {
		end := endAt(e.ends, firstStart)
		last := changes[len(changes)-1]
		end.Position = last.Position + (end.Nanoseconds-last.Nanoseconds)*48/1_000_000
		changes = append(changes, end)
	}
	for len(changes) > 0 && changes[len(changes)-1].Nanoseconds > uint64(machineZero+until*1e9) {
		changes = changes[:len(changes)-1]
	}
	return changes
}

func (e brokenJam) files(now float64) filesClock {
	files := filesFrom(1, now)
	for _, each := range e.breaks {
		if now >= each.at {
			files.Frame = filesFrom(1, now).Frame - each.lost
		}
	}
	return files
}

// lines are those of the recorder for each second after one, up to another.
func (e brokenJam) lines(after, until float64) [][2]int64 {
	var lines [][2]int64
	for now := after + 1; now <= until; now++ {
		files := e.files(now)
		lines = append(lines, [2]int64{files.Nanoseconds, files.Frame})
	}
	return lines
}

// An operator that comes back finds the same bars as one that was there.
func TestEveryBreakOfAnAbsenceIsInTheStatus(t *testing.T) {
	t.Parallel()
	const start = "48000:120/4@1.1"
	cases := []struct {
		name string
		brokenJam
		want string
	}{
		{"two breaks", brokenJam{breaks: []aBreak{{9, 960}, {29, 2400}}}, start + " 383040:120/4@4.3 1341600:120/4@14.3"},
		{"the recorder fills most of both at the second one", brokenJam{breaks: []aBreak{{9, 2880}, {29, 768}}}, start + " 381120:120/4@4.3 1343232:120/4@14.3"},
		{"three breaks", brokenJam{breaks: []aBreak{{9, 960}, {29, 2400}, {100, 3360}}}, start + " 383040:120/4@4.3 1341600:120/4@14.3 4748640:120/4@50.1"},
		{"three breaks, and the first one moves no bar", brokenJam{breaks: []aBreak{{9, 96}, {29, 960}, {100, 3360}}}, start + " 1343040:120/4@14.3 4748640:120/4@50.1"},
		{"a break, and the clock stops", brokenJam{breaks: []aBreak{{9, 960}}, ends: 40}, start + " 383040:120/4@4.3 until 1871040"},
		{"two breaks, and the clock stops", brokenJam{breaks: []aBreak{{9, 960}, {29, 2400}}, ends: 40}, start + " 383040:120/4@4.3 1341600:120/4@14.3 until 1869600"},
	}
	for _, c := range cases {
		look := func(t *testing.T, held []recording.TempoChange, now float64, files *filesClock, missed []filesClock) []recording.TempoChange {
			t.Helper()
			said := conductorState{State: conductorRunning, Changes: c.changes(now)}
			j := jam{said: said, files: files, rate: 48_000, isActive: true}
			return j.tempo(j.replay(missed, held))
		}
		first := []recording.TempoChange{{Frame: 48_000, Tempo: meter(120, 4, 4), StartAt: firstStart, Bar: 1, Beat: 1}}
		t.Run(c.name+", the operator was there", func(t *testing.T) {
			held, before := first, new(c.files(8))
			before.follow(nil, 48_000)
			for now := 9.0; now <= 200; now++ {
				files := c.files(now)
				files.follow(before, 48_000)
				before = &files
				held = look(t, held, now, before, nil)
			}
			if got := tempoLog(held); got != c.want {
				t.Errorf("the entries are\n%q, want\n%q", got, c.want)
			}
		})
		for _, lasted := range []float64{102, 200} {
			t.Run(fmt.Sprintf("%s, it was away until second %v", c.name, lasted), func(t *testing.T) {
				held := first
				// The recorder tells the same again after a second absence.
				for range 2 {
					missed := missedClocks(c.lines(1, lasted), nil, 48_000)
					files := c.files(lasted + 1)
					files.follow(newestMissed(missed, nil, &files), 48_000)
					for range 2 {
						held = look(t, held, lasted+1, &files, missed)
					}
				}
				if got := tempoLog(held); got != c.want {
					t.Errorf("the entries are\n%q, want\n%q", got, c.want)
				}
			})
		}
	}
}

// A recorder that restarted knows only what came after that. The operator places what it
// can, as without any of the lines.
func TestTheRecorderKnowsOnlyTheEndOfAnAbsence(t *testing.T) {
	t.Parallel()
	of := brokenJam{breaks: []aBreak{{9, 960}, {29, 2400}, {100, 3360}}}
	held := []recording.TempoChange{{Frame: 48_000, Tempo: meter(120, 4, 4), StartAt: firstStart, Bar: 1, Beat: 1}}
	for _, c := range []struct {
		name string
		from float64
		want string
	}{
		{"since before the last break", 90, "48000:120/4@1.1 4748640:120/4@50.1"},
		{"since soon after the second break", 40, "48000:120/4@1.1 1341600:120/4@14.3 4748640:120/4@50.1"},
		{"nothing", 110, "48000:120/4@1.1 4748640:120/4@50.1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			missed := missedClocks(of.lines(c.from, 110), nil, 48_000)
			files := of.files(111)
			if len(missed) == 0 {
				files.follow(nil, 48_000)
			} else {
				files.follow(newestMissed(missed, nil, &files), 48_000)
			}
			j := jam{said: conductorState{State: conductorRunning, Changes: of.changes(111)}, files: &files, rate: 48_000, isActive: true}
			if got := tempoLog(j.tempo(j.replay(missed, held))); got != c.want {
				t.Errorf("the entries are\n%q, want\n%q", got, c.want)
			}
		})
	}
}

// A change of the tempo from before the first line stays, and nothing before it goes away.
func TestAReplayNeverTakesAnEntryAway(t *testing.T) {
	t.Parallel()
	rock, slow := meter(120, 4, 4), meter(60, 4, 4)
	anew := changeAt(100, firstStart, 40, 1, slow)
	anew.NewClock, anew.Position = true, 5
	lost := changeAt(9, firstStart, 4, 3, slow)
	lost.NewClock, lost.Position = true, 900
	held := []recording.TempoChange{{Frame: 48_000, Tempo: rock, StartAt: firstStart, Bar: 1, Beat: 1}}
	j := jam{said: conductorState{Changes: []conductorChange{changeAt(0, firstStart, 0, 1, rock), lost, anew}}, rate: 48_000}
	missed := missedClocks(brokenJam{}.lines(95, 105), nil, 48_000)
	if got, want := tempoLog(j.replay(missed, held)), tempoLog(held); got != want {
		t.Errorf("the entries are %q, want %q", got, want)
	}
}

// Two breaks of 20 and 30 milliseconds while no operator runs, with the whole operator.
func TestTwoBreaksWhileTheOperatorWasAwayAreInTheStatus(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// answer is the one of GET /clocks, from the lines of the recorder.
		answer func(lines [][2]int64) string
		// absences is how often the operator goes away and comes back. With 0, it stays, and
		// only the connection to the recorder is gone.
		absences int
		want     string
	}{
		{"the recorder has them", clocksOf, 1, "72000:120/4@6.1 359040:120/4@9.1 1317600:120/4@19.1"},
		{"the operator is away twice", clocksOf, 2, "72000:120/4@6.1 359040:120/4@9.1 1317600:120/4@19.1"},
		{"the operator can't reach the recorder", clocksOf, 0, "72000:120/4@6.1 359040:120/4@9.1 1317600:120/4@19.1"},
		{"an older recorder", func([][2]int64) string { return "" }, 1, "72000:120/4@6.1 1317599:120/4@19.1"},
		{"an answer that never comes", func([][2]int64) string { return "hangs" }, 1, "72000:120/4@6.1 1317599:120/4@19.1"},
		{"an answer that is no JSON", func([][2]int64) string { return `{"clocks":[[1` }, 1, "72000:120/4@6.1 1317599:120/4@19.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				j := w.jam(t, 5)
				j.session()
				j.plays(3)
				if c.absences == 0 {
					w.recorders.setDown(true)
				} else {
					w.stop()
				}
				var lines [][2]int64
				for _, lost := range []time.Duration{20 * time.Millisecond, 30 * time.Millisecond} {
					j.saves = j.saves.Add(lost)
					j.says(func(state *conductorState) {
						anew := changeAt(float64(2*j.bar), state.Run, j.bar, 1, state.Tempo)
						anew.NewClock, anew.Position = true, uint64(5*len(state.Changes))
						state.Changes = append(slices.Clone(state.Changes), anew)
					})
					for range 20 {
						w.wait(second)
						files := filesFrom(j.saves.Sub(j.began).Seconds(), j.now())
						lines = append(lines, [2]int64{files.Nanoseconds, files.Frame})
					}
					j.bar += 10
				}
				w.wait(90 * second)
				j.says(func(state *conductorState) {
					last := state.Changes[len(state.Changes)-1]
					bars := int(j.now()/2) - last.Bar
					state.Bar = barAt(float64(2*(last.Bar+bars)), last.Bar+bars)
					state.Bar.Position = last.Position + uint64(bars)*96_000
				})
				j.saved()
				w.recorders.change(func() { w.recorders.clocks = c.answer(lines) })
				w.recorders.setDown(false)
				w.wait(maxReconnect)
				j.saved()
				w.wait(second)
				for round := range c.absences {
					if round > 0 {
						w.stop()
						w.wait(second)
					}
					w.run(t)
					w.wait(second)
					j.saved()
					w.wait(clocksTime + 2*second)
				}
				j.expectTempo(c.want)
			})
		})
	}
}

func clocksOf(lines [][2]int64) string {
	text, _ := json.Marshal(map[string]any{"clocks": lines})
	return string(text)
}

// The recorder restarted after the break, so its first line is from later. The operator
// places the break as it does without any of the lines.
func TestABreakFromBeforeTheFirstClockOfTheRecorder(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func([][2]int64) string{
		"an older recorder":         func([][2]int64) string { return "" },
		"a recorder that restarted": clocksOf,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				j := w.jam(t, 5)
				j.session()
				j.plays(3)
				w.stop()
				j.saves = j.saves.Add(20 * time.Millisecond)
				j.says(func(state *conductorState) {
					anew := changeAt(float64(2*j.bar), state.Run, j.bar, 1, state.Tempo)
					anew.NewClock, anew.Position = true, 5
					state.Changes = append(slices.Clone(state.Changes), anew)
				})
				w.wait(200 * second)
				var lines [][2]int64
				for range 100 {
					w.wait(second)
					files := filesFrom(j.saves.Sub(j.began).Seconds(), j.now())
					lines = append(lines, [2]int64{files.Nanoseconds, files.Frame})
				}
				j.bar += 150
				j.says(func(state *conductorState) {
					state.Bar = barAt(float64(2*j.bar), j.bar)
					state.Bar.Position = 5 + 300*48_000
				})
				j.saved()
				w.recorders.change(func() { w.recorders.clocks = answer(lines) })
				w.run(t)
				w.wait(second)
				j.saved()
				w.wait(2 * second)
				j.expectTempo("72000:120/4@6.1 359040:120/4@9.1")
			})
		})
	}
}

// The operator is there the whole time. A new clock at second 9 costs 2.5 milliseconds,
// which moves no bar. Much later, the connection to the recorder pauses for 3 seconds. By
// then the crystals are 3 milliseconds apart, which isn't a loss at the break.
func TestAShortPauseOfTheConnectionAddsNoEntry(t *testing.T) {
	t.Parallel()
	const crystal = 1 - 60e-6
	nanoseconds := func(second float64) uint64 { return uint64(machineZero + math.Round(second/crystal*1e9)) }
	line := func(second float64) filesClock {
		return filesClock{Nanoseconds: int64(nanoseconds(second)), Frame: int64((second-1)*48_000) - 120}
	}
	rock := meter(120, 4, 4)
	anew := changeAt(9, firstStart, 4, 3, rock)
	anew.NewClock, anew.Position, anew.Nanoseconds = true, 5, nanoseconds(9)
	held := []recording.TempoChange{{Frame: 48_000, Tempo: rock, StartAt: firstStart, Bar: 1, Beat: 1}}
	before, now := line(56), line(60)
	before.since = line(1).Nanoseconds
	var lines [][2]int64
	for second := 57.0; second < 60; second++ {
		lines = append(lines, [2]int64{line(second).Nanoseconds, line(second).Frame})
	}
	missed := missedClocks(lines, &before, 48_000)
	now.follow(newestMissed(missed, &before, &now), 48_000)
	bar := &conductorBar{Number: 29, Position: 5 + 49*48_000, Nanoseconds: nanoseconds(58)}
	j := jam{said: conductorState{State: conductorRunning, Bar: bar, Changes: []conductorChange{changeAt(0, firstStart, 0, 1, rock), anew}}, files: &now, rate: 48_000, isActive: true}
	if got, want := tempoLog(j.tempo(j.replay(missed, held))), "48000:120/4@1.1"; got != want {
		t.Errorf("the entries are %q, want %q", got, want)
	}
}

// The connection to the recorder is gone for a while, and the operator stays.
func TestTheOperatorAsksForTheClocksThatItMissed(t *testing.T) {
	t.Parallel()
	line := func(at, frame int64) recorderState {
		return recorderState{Capturing: true, SampleRate: 48_000, Clock: &filesClock{Nanoseconds: at * 1e9, Frame: frame}}
	}
	for _, c := range []struct {
		name   string
		before *filesClock
		next   recorderState
		want   bool
	}{
		{"the first line", nil, line(9, 48_000), true},
		{"the next second", line(8, 0).Clock, line(9, 48_000), false},
		{"after a while", line(8, 0).Clock, line(20, 48_000), true},
		{"no audio yet", nil, recorderState{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := missesClocks(c.before, c.next.Clock); got != c.want {
				t.Errorf("it asks: %t, want %t", got, c.want)
			}
		})
	}
}

// The recorder's own test writes the same example. Its files miss 20 milliseconds.
func TestTheExampleOfTheClocks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		recorders := startFakeRecorders(t)
		recorders.clocks = readTestdata(t, "clocks.json")
		reader := &stateReader{address: "recorder.pod:8080", transport: recorders}
		lines, err := reader.askForClocks(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		missed := missedClocks(lines, nil, 48_000)
		if len(missed) != 3 || missed[1].whole != 0 || missed[2].whole != missed[1].Nanoseconds {
			t.Errorf("the clocks are %+v, want 3 with a loss before the last one", missed)
		}
	})
}

// The lines that the operator has already don't count again.
func TestOnlyTheMissedClocksAreReplayed(t *testing.T) {
	t.Parallel()
	of := brokenJam{breaks: []aBreak{{9, 960}}}
	last := of.files(7)
	last.follow(nil, 48_000)
	missed := missedClocks(of.lines(1, 12), &last, 48_000)
	if len(missed) != 5 || missed[0].Frame != of.files(8).Frame {
		t.Fatalf("there are %d lines from %+v on, want 5 from second 8 on", len(missed), missed)
	}
	if got, want := missed[4].whole, of.files(8).Nanoseconds; got != want || missed[4].since != last.since {
		t.Errorf("the last line without the loss is at %d, want %d", got, want)
	}
	if math.Abs(float64(missed[4].Nanoseconds-machineZero)-12e9) > 1 {
		t.Errorf("the last line is from %d", missed[4].Nanoseconds)
	}
}
