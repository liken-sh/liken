package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// The clocks of the Sink and of the machine at the second 0 of a jam.
	sinkZero    = 62_160_000
	machineZero = 1_295_000_020_000_000

	firstStart  = "2026-12-29T20:14:07Z"
	secondStart = "2026-12-29T20:31:40Z"
)

func meter(beatsPerMinute float64, beats, unit int) recording.Tempo {
	return recording.Tempo{BeatsPerMinute: beatsPerMinute, Beats: beats, Unit: unit}
}

// changeAt is a change at a second of the jam.
func changeAt(seconds float64, run string, bar, beat int, tempo recording.Tempo) conductorChange {
	return conductorChange{Run: run, Bar: bar, Beat: beat, SampleRate: 48_000, Tempo: tempo,
		Position: uint64(sinkZero + math.Round(seconds*48_000)), Nanoseconds: uint64(machineZero + math.Round(seconds*1e9))}
}

func barAt(seconds float64, number int) *conductorBar {
	at := changeAt(seconds, "", 0, 1, recording.Tempo{})
	return &conductorBar{Number: number, Position: at.Position, Nanoseconds: at.Nanoseconds}
}

// filesFrom is the clock of a recorder whose files began at a second of the jam, at
// a later second.
func filesFrom(began, now float64) filesClock {
	return filesClock{Nanoseconds: int64(machineZero + now*1e9), Frame: int64((now - began) * 48_000)}
}

// endAt is the end of a run at a second of the jam.
func endAt(seconds float64, run string) conductorChange {
	at := changeAt(seconds, run, 0, 0, recording.Tempo{})
	return conductorChange{Run: run, End: true, Position: at.Position, Nanoseconds: at.Nanoseconds}
}

// tempoLog writes each entry as frame:tempo/beats@bar.beat.
func tempoLog(entries []recording.TempoChange) string {
	var parts []string
	for _, each := range entries {
		run := ""
		if each.StartAt == secondStart {
			run = " again"
		}
		if each.EndFrame != nil {
			run += fmt.Sprintf(" until %d", *each.EndFrame)
		}
		parts = append(parts, fmt.Sprintf("%d:%v/%d@%d.%d%s", each.Frame, each.BeatsPerMinute, each.Beats, each.Bar, each.Beat, run))
	}
	return strings.Join(parts, " ")
}

// At 120 in 4/4, a bar has 2 seconds and 96,000 frames.
func TestWhereTheTempoIsInTheFiles(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	start := changeAt(0, firstStart, 0, 1, rock)
	anew := func(c conductorChange) conductorChange {
		c.NewClock = true
		c.Position = 5
		return c
	}
	held := func(frame int64, bar int) []recording.TempoChange {
		return []recording.TempoChange{{Frame: frame, Tempo: rock, StartAt: firstStart, Bar: bar, Beat: 1}}
	}
	cases := []struct {
		name    string
		changes []conductorChange
		bar     *conductorBar
		files   filesClock
		held    []recording.TempoChange
		want    string
	}{
		{"the clock starts in the session", []conductorChange{start}, barAt(0, 0), filesFrom(-10, 1), nil, "480000:120/4@0.1"},
		{"the session starts in a bar", []conductorChange{start}, barAt(20, 10), filesFrom(18.5, 20.5), nil, "72000:120/4@10.1"},
		{"the session starts with a bar", []conductorChange{start}, barAt(20, 10), filesFrom(20, 20.5), nil, "0:120/4@10.1"},
		{"no bar began yet", []conductorChange{start}, barAt(18, 9), filesFrom(18.5, 19.5), nil, ""},
		{"the clock stopped before the session", []conductorChange{start}, barAt(18, 9), filesFrom(30, 31), nil, ""},
		{"another tempo before the session", []conductorChange{start, changeAt(4, firstStart, 2, 1, meter(60, 3, 4))}, barAt(10, 4), filesFrom(8, 11), nil, "96000:60/3@4.1"},
		{"another tempo in the middle of the bar in which the session starts",
			[]conductorChange{start, changeAt(5, firstStart, 2, 3, meter(60, 4, 4))}, barAt(7, 3), filesFrom(4.5, 8), nil, "120000:60/4@3.1"},
		{"another tempo in the session", []conductorChange{start, changeAt(9, firstStart, 4, 3, meter(60, 4, 4))}, barAt(11, 5), filesFrom(1, 12), nil,
			"48000:120/4@1.1 384000:60/4@4.3"},
		{"only what is new", []conductorChange{start, changeAt(9, firstStart, 4, 3, meter(60, 4, 4))}, barAt(11, 5), filesFrom(1, 12), held(48_010, 1), "48010:120/4@1.1 384000:60/4@4.3"},
		{"nothing is new", []conductorChange{start}, barAt(20, 10), filesFrom(1, 21), held(48_000, 1), "48000:120/4@1.1"},
		{"a second start at the same tempo", []conductorChange{start, changeAt(20.25, secondStart, 0, 1, rock)}, barAt(20.25, 0), filesFrom(1, 21), held(48_000, 1), "48000:120/4@1.1 924000:120/4@0.1 again"},
		{"a second start, and the session started between the two", []conductorChange{start, changeAt(20.25, secondStart, 0, 1, rock)}, barAt(20.25, 0), filesFrom(10.5, 21), nil, "468000:120/4@0.1 again"},
		{"the conductor forgot the first start", []conductorChange{changeAt(20.25, secondStart, 0, 1, rock)}, barAt(20.25, 0), filesFrom(1, 21), held(48_000, 1), "48000:120/4@1.1 924000:120/4@0.1 again"},
		{"a new clock of the Sink at the same tempo", []conductorChange{start, anew(changeAt(9, firstStart, 4, 3, rock))}, barAt(8, 4), filesFrom(1, 10), held(48_000, 1), "48000:120/4@1.1"},
		{"the session starts after a new clock", []conductorChange{start, anew(changeAt(9, firstStart, 4, 3, rock))},
			&conductorBar{Number: 5, Position: 5 + 48_000, Nanoseconds: machineZero + 10e9}, filesFrom(9.5, 11), nil, "24000:120/4@5.1"},
		{"a new clock before the first bar after it", []conductorChange{start, anew(changeAt(9, firstStart, 4, 3, rock))}, barAt(8, 4), filesFrom(7, 9.5), nil, "48000:120/4@4.1"},
		{"the clock stops in the session", []conductorChange{start, endAt(12, firstStart)}, barAt(10, 5), filesFrom(1, 13), held(48_000, 1), "48000:120/4@1.1 until 528000"},
		{"the clock started and stopped since the last look", []conductorChange{start, endAt(12, firstStart)}, barAt(10, 5), filesFrom(-10, 13), nil, "480000:120/4@0.1 until 1056000"},
		{"the clock stopped where the next bar of the session would begin", []conductorChange{start, endAt(12, firstStart)}, barAt(10, 5), filesFrom(10.5, 13), nil, ""},
		{"a stop after another tempo", []conductorChange{start, changeAt(9, firstStart, 4, 3, meter(60, 4, 4)), endAt(15, firstStart)}, barAt(11, 5), filesFrom(1, 16), nil,
			"48000:120/4@1.1 384000:60/4@4.3 until 672000"},
		{"a stop, and a second start", []conductorChange{start, endAt(12, firstStart), changeAt(20.25, secondStart, 0, 1, rock)}, barAt(20.25, 0), filesFrom(1, 21), nil,
			"48000:120/4@1.1 until 528000 924000:120/4@0.1 again"},
		{"a second stop", []conductorChange{start, endAt(12, firstStart), changeAt(20, secondStart, 0, 1, rock), endAt(24, secondStart)}, barAt(22, 1), filesFrom(1, 25), nil,
			"48000:120/4@1.1 until 528000 912000:120/4@0.1 again until 1104000"},
		{"a session that starts after the first stop", []conductorChange{start, endAt(12, firstStart), changeAt(20, secondStart, 0, 1, rock)}, barAt(20, 0), filesFrom(13, 21), nil,
			"336000:120/4@0.1 again"},
		{"a stop too long ago to compare, before a start on another clock", []conductorChange{start, endAt(12, firstStart), anew(changeAt(95, secondStart, 0, 1, rock))}, barAt(10, 5), filesFrom(1, 100), held(48_000, 1),
			"48000:120/4@1.1 until 528000 4512000:120/4@0.1 again"},
		{"another tempo at a place that nobody can tell", []conductorChange{start, anew(changeAt(9, firstStart, 4, 3, rock)), changeAt(20, firstStart, 10, 1, meter(60, 4, 4)), anew(changeAt(95, firstStart, 28, 4, meter(60, 4, 4)))}, barAt(10, 5), filesFrom(1, 100), held(48_000, 1),
			""},
		{"the recorder says nothing since a change that nobody noted", []conductorChange{start, anew(changeAt(18, firstStart, 9, 1, meter(60, 4, 4)))}, barAt(98, 29), filesFrom(1, 20), held(48_000, 1), "48000:120/4@1.1"},
		{"a change that nobody noted, on the clock of the start", []conductorChange{start, changeAt(18, firstStart, 9, 1, meter(60, 4, 4))}, barAt(98, 29), filesFrom(1, 20), held(48_000, 1), "48000:120/4@1.1 816000:60/4@9.1"},
		{"the recorder says nothing while the tempo changes", []conductorChange{start, anew(changeAt(90, firstStart, 45, 1, meter(60, 4, 4)))}, barAt(10, 5), filesFrom(1, 20), held(48_000, 1), "48000:120/4@1.1"},
		{"the recorder's clock is an hour old", []conductorChange{start}, barAt(3600, 1800), filesFrom(-10, 1), nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			j := jam{conductorState{State: conductorRunning, Bar: c.bar, Changes: c.changes}, &c.files, 48_000, false}
			if got := tempoLog(j.tempo(c.held)); got != c.want {
				t.Errorf("the entries are %q, want %q", got, c.want)
			}
		})
	}
}

// The crystal of the interface is 100 parts per million faster than the one of the
// machine. An hour of that is 17,280 frames. The second between the bar and what the
// recorder said leaves 5, which is a tenth of a millisecond.
func TestTheDriftOfAnHourMovesNoBar(t *testing.T) {
	t.Parallel()
	start := changeAt(0, firstStart, 0, 1, meter(120, 4, 4))
	bar := &conductorBar{Number: 1800, Position: sinkZero + 1800*96_000, Nanoseconds: uint64(math.Round(machineZero + 3600e9/1.0001))}
	files := filesClock{Nanoseconds: int64(bar.Nanoseconds) + 1e9, Frame: 1799*96_000 + 48_005}
	got := jam{conductorState{State: conductorRunning, Bar: bar, Changes: []conductorChange{start}}, &files, 48_000, false}.tempo(nil)
	if want := "5:120/4@1.1"; tempoLog(got) != want {
		t.Errorf("the first bar is %q, want %q", tempoLog(got), want)
	}
}

func TestAFileWithAnotherRateThanTheSink(t *testing.T) {
	t.Parallel()
	files := filesFrom(-10, 1)
	files.Frame *= 2
	got := jam{conductorState{Bar: barAt(20, 10), Changes: []conductorChange{changeAt(0, firstStart, 0, 1, meter(120, 4, 4))}}, &files, 96_000, false}.tempo(nil)
	if want := "960000:120/4@0.1"; tempoLog(got) != want {
		t.Errorf("the first bar is %q, want %q", tempoLog(got), want)
	}
}

func TestWhichSessionHasOneTempo(t *testing.T) {
	t.Parallel()
	entry := func(frame int64) recording.TempoChange {
		return recording.TempoChange{Frame: frame, StartAt: fmt.Sprint(frame)}
	}
	cases := []struct {
		name   string
		frames int64
		held   []recording.TempoChange
		want   bool
	}{
		{"none", 1000, nil, false},
		{"one", 1000, []recording.TempoChange{entry(10)}, true},
		{"two", 1000, []recording.TempoChange{entry(10), entry(500)}, false},
		{"the second one is after the end", 1000, []recording.TempoChange{entry(10), entry(1000)}, true},
		{"the end isn't known yet", 0, []recording.TempoChange{entry(10), entry(1000)}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := (recording.Status{Frames: c.frames, Tempo: c.held}).OneTempo(0); (got != nil) != c.want {
				t.Errorf("the tempo is %+v, want one: %t", got, c.want)
			}
		})
	}
}

// The bars moved at two places, and the clock then stopped. The song page takes its bars
// from the first entry.
func TestOneTempoWhoseBarsMoved(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	held := recording.Status{Frames: 960_000, Tempo: []recording.TempoChange{
		{Frame: 48_000, Tempo: rock, StartAt: firstStart, Bar: 1, Beat: 1},
		{Frame: 383_000, Tempo: rock, StartAt: firstStart, Bar: 4, Beat: 3},
		{Frame: 526_000, Tempo: rock, StartAt: firstStart, Bar: 6, Beat: 1, EndFrame: new(int64(718_000))},
	}}
	before := tempoLog(held.Tempo)
	one := held.OneTempo(0)
	if one == nil {
		t.Fatal("there is no tempo, want one")
	}
	if got, want := tempoLog([]recording.TempoChange{*one}), "48000:120/4@1.1 until 718000"; got != want {
		t.Errorf("the tempo is %q, want %q", got, want)
	}
	if got := tempoLog(held.Tempo); got != before {
		t.Errorf("the entries became %q, want %q", got, before)
	}
	held.Tempo[1].Tempo = meter(90, 4, 4)
	if one := held.OneTempo(0); one != nil {
		t.Errorf("a session with another tempo in between has the tempo %+v, want none", one)
	}
}

// savedJam is a clock that runs and a recorder that saves, both on the time of the
// test.
type savedJam struct {
	*world
	t     *testing.T
	began time.Time
	// saves is when the files of the session began.
	saves time.Time
	bar   int
	// gaps is how many gaps the recorder told.
	gaps int
}

func followingAClock(r *recording.Recording) {
	r.Spec.Clock = &recording.ClockOf{Recorder: recorderName}
}

// jam starts the clock at 120 in 4/4, and lets it run for some bars.
func (w *world) jam(t *testing.T, bars int) *savedJam {
	t.Helper()
	w.conduct(t, startsAt(0))
	j := &savedJam{world: w, t: t, began: time.Now()}
	j.says(func(state *conductorState) {
		state.Tempo, state.Changes = meter(120, 4, 4), []conductorChange{changeAt(0, state.Run, 0, 1, meter(120, 4, 4))}
	})
	j.plays(bars)
	return j
}

func (j *savedJam) now() float64 { return time.Since(j.began).Seconds() }

func (j *savedJam) says(act func(state *conductorState)) {
	conductor := j.recorders.conductor
	conductor.change(func() { act(&conductor.state) })
	synctest.Wait()
}

// plays lets bars of 2 seconds pass. The recorder says each second how far it is.
func (j *savedJam) plays(bars int) {
	for range bars {
		j.says(func(state *conductorState) { state.Bar = barAt(float64(2*j.bar), j.bar) })
		for range 2 {
			j.wait(second)
			j.saved()
		}
		j.bar++
	}
}

// saved is the line of the recorder for each second of audio.
func (j *savedJam) saved() {
	if j.saves.IsZero() {
		return
	}
	files := filesFrom(j.saves.Sub(j.began).Seconds(), j.now())
	j.recorders.sayText(fmt.Sprintf(`{"capturing":true,"startedAt":"2026-12-22T00:15:02.12Z","frames":%d,"sampleRate":48000,"gaps":%d,"gapFrames":0,"clock":{"id":52,"cookie":9,"position":1,"nanoseconds":%d,"frame":%d}}`,
		files.Frame, j.gaps, files.Nanoseconds, files.Frame))
	synctest.Wait()
}

// session starts a Recording half a second into a bar.
func (j *savedJam) session(changes ...func(*recording.Recording)) {
	j.wait(second / 2)
	j.saves = time.Now()
	j.api.put(recordingsKind, tuesdayPractice(append([]func(*recording.Recording){followingAClock}, changes...)...))
	j.wait(second / 2)
	j.saved()
	j.wait(second)
	j.bar++
}

func (j *savedJam) expectTempo(want string) {
	j.t.Helper()
	if got := tempoLog(j.recording(j.t).Status.Tempo); got != want {
		j.t.Errorf("status.tempo is %q, want %q", got, want)
	}
}

func TestASessionKnowsTheTempoOfItsClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session()
		j.expectTempo("")
		j.plays(3)
		j.expectTempo("72000:120/4@6.1")

		before := w.api.count("")
		j.plays(20)
		if got := w.api.count(""); got != before {
			t.Errorf("20 bars caused %d writes, want none", got-before)
		}

		j.says(func(state *conductorState) {
			state.Tempo = meter(90, 3, 4)
			state.Changes = append(slices.Clone(state.Changes), changeAt(float64(2*j.bar), state.Run, j.bar, 1, state.Tempo))
			state.Bar = barAt(float64(2*j.bar), j.bar)
		})
		const want = "72000:120/4@6.1 2280000:90/3@29.1"
		j.expectTempo(want)
		expectNothingPruned(t, clone(w.recording(t)))

		w.disarm()
		if got := tempoLog(w.session(t).Tempo); got != want {
			t.Errorf("the archive got the tempo %q, want %q", got, want)
		}
		w.cluster.finishJob(archiveKey, archives(t))
		w.wait(second)
		w.expectSessionArchived(t)
		j.expectTempo(want)
	})
}

// Somebody stops the drums and goes on without them.
func TestAJamThatStopsWhileTheSessionGoesOn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session()
		j.plays(3)
		run := ""
		j.says(func(state *conductorState) {
			run, state.State = state.Run, conductorStopped
			state.Changes = append(slices.Clone(state.Changes), endAt(float64(2*j.bar), run))
		})
		for range 60 {
			j.wait(second)
			j.saved()
		}
		const want = "72000:120/4@6.1 until 360000"
		j.expectTempo(want)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
		expectNothingPruned(t, clone(w.recording(t)))
		w.disarm()
		if got := tempoLog(w.session(t).Tempo); got != want {
			t.Errorf("the archive got the tempo %q, want %q", got, want)
		}
	})
}

// follow-clock tells only the newest changes. The status has the others already.
func TestASessionKeepsTheChangesThatNobodyTellsAnyMore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session()
		j.plays(3)
		const more = mostChangesTold + 50
		for index := range more {
			j.says(func(state *conductorState) {
				at := float64(2 * j.bar)
				state.Changes = append(slices.Clone(state.Changes), changeAt(at, state.Run, j.bar, 1, meter([]float64{119, 121}[index%2], 4, 4)))
				state.Changes = state.Changes[max(0, len(state.Changes)-mostChangesTold):]
			})
			j.plays(1)
		}
		held := w.recording(t).Status.Tempo
		if len(held) != more+1 || tempoLog(held[:2]) != "72000:120/4@6.1 360000:119/4@9.1" {
			t.Errorf("the tempo has %d entries, and begins with %q, want %d with the first ones", len(held), tempoLog(held[:min(2, len(held))]), more+1)
		}
		for index := 1; index < len(held); index++ {
			if held[index].Bar != 8+index || held[index].Frame <= held[index-1].Frame {
				t.Fatalf("the entry %d is %+v, want the bar %d", index, held[index], 8+index)
			}
		}
	})
}

// The next operator finds the tempo in the status, and what is new at the conductor.
func TestTheTempoOutlastsTheOperator(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session()
		j.plays(3)
		w.stop()
		j.says(func(state *conductorState) {
			state.Changes = append(slices.Clone(state.Changes), changeAt(float64(2*j.bar), state.Run, j.bar, 1, meter(60, 4, 4)))
			state.Bar = barAt(float64(2*j.bar), j.bar)
		})
		w.run(t)
		w.wait(5 * second)
		j.expectTempo("72000:120/4@6.1 360000:60/4@9.1")
	})
}

// Whatever happens to the clock, the session has the same files, the same
// conditions, and no more pods.
func TestNoFaultOfTheClockReachesTheSession(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		act   func(j *savedJam)
		tempo string
	}{
		{"the Recorder is gone", func(j *savedJam) { j.api.remove(recordersKind, practiceKey) }, "72000:120/4@6.1"},
		{"the conductor's pod is gone", func(j *savedJam) { j.api.remove(podsKind, conductorKey+"-0") }, "72000:120/4@6.1"},
		{"the conductor hangs", func(j *savedJam) {
			j.recorders.conductor.change(func() { j.recorders.conductor.silent = true })
		}, "72000:120/4@6.1"},
		{"the conductor starts again", func(j *savedJam) { j.recorders.conductor.restart() }, "72000:120/4@6.1"},
		{"a tempo that makes no sense", func(j *savedJam) {
			j.says(func(state *conductorState) { state.Changes = []conductorChange{{Run: secondStart}} })
		}, "72000:120/4@6.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				j := w.jam(t, 5)
				j.session()
				j.plays(3)
				c.act(j)
				for range 60 {
					w.wait(second)
					j.saved()
				}
				j.expectTempo(c.tempo)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
				if pods := w.api.count("create pods " + recorderKey); pods != 1 {
					t.Errorf("the session had %d pods, want one", pods)
				}
				w.disarm()
				w.cluster.finishJob(archiveKey, archives(t))
				w.wait(second)
				w.expectSessionArchived(t)
			})
		})
	}
}

// CLOCK_MONOTONIC of two machines can't be compared.
func TestAClockOnAnotherMachineGivesNoTempo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		w.api.edit(podsKind, conductorKey+"-0", func(p object) { p["spec"].(object)["nodeName"] = "node-2" })
		j.session()
		j.plays(5)
		j.expectTempo("")
	})
}

func TestASessionWithoutAClockHasNoTempo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session(func(r *recording.Recording) { r.Spec.Clock = nil })
		j.plays(5)
		j.expectTempo("")
		if file := w.recorderFile(t); strings.Contains(file, "logClock") || strings.Contains(file, "tempo") {
			t.Errorf("the recorder got\n%s\nwant nothing about a clock", file)
		}
	})
}

func TestTheRecorderOfASessionWithAClockLogsIts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.arm(t, followingAClock)
		started := stored[pod](t, w.api, podsKind, recorderKey)
		held := stored[corev1.ConfigMap](t, w.api, configMapsKind, namespace+"/"+started.Spec.Volumes[0].ConfigMap.Name)
		if file := held.Data[sessionKey]; !strings.Contains(file, `"logClock": true`) {
			t.Errorf("the recorder got\n%s\nwant logClock", file)
		}
	})
}

// The conductor's example has a start and its end, 10 seconds later.
func TestTheConductorSaysWhereItsClockStopped(t *testing.T) {
	t.Parallel()
	lines := strings.Split(readTestdata(t, "conduct-state.jsonl"), "\n")
	index := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, `"end":true`) })
	said, err := readConductorState([]byte(lines[index]))
	if err != nil {
		t.Fatal(err)
	}
	files := filesClock{Nanoseconds: int64(said.Changes[0].Nanoseconds), Frame: 48_000}
	if got := tempoLog(jam{said, &files, 48_000, false}.tempo(nil)); !strings.HasPrefix(got, "48000:96/4@0.1") || !strings.HasSuffix(got, " until 528000") {
		t.Errorf("the tempo is %q, want its start and its end", got)
	}
}

// Both programs read the example of recorder/testdata.
func TestTheExampleOfASessionWithAClock(t *testing.T) {
	t.Parallel()
	file := roundTrips[sessionFile](t, readTestdata(t, "session-tempo.json"))
	r := new(tuesdayPractice(followingAClock))
	r.Status.Snapshot, r.Status.Tempo = &recording.Snapshot{Source: sourceName}, file.Tempo
	if got := archiveSession(r).Tempo; tempoLog(got) != "75120:96/4@14.1 14595120:92.5/6@135.1 until 28995120" {
		t.Errorf("the archive gets the tempo %q", tempoLog(got))
	}
}

// The conductor keeps 1,000 changes, and the operator reads lines of 64 KB.
func TestTheChangesOfALongEveningFitIntoALine(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		run := "2026-12-29T20:14:07.123456789+01:00"
		many := make([]conductorChange, 1000)
		for index := range many {
			many[index] = conductorChange{Run: run, Bar: 1_000_000 + index, Beat: 32, Position: math.MaxUint64, Nanoseconds: math.MaxUint64, SampleRate: 192_000, NewClock: true, Tempo: meter(239.99999999999997, 32, 16)}
		}
		f.conductor.change(func() {
			f.conductor.state = conductorState{State: conductorRunning, Run: run, Tempo: many[0].Tempo, Changes: many}
		})
		f.wait(second)
		line, _ := f.conductor.program().line()
		if len(line) > maxLine {
			t.Errorf("the line has %d bytes, want at most %d", len(line), maxLine)
		}
		if got := f.says(t).Changes; len(got) != mostChangesTold || got[len(got)-1] != many[999] {
			t.Errorf("there are %d changes, want the newest %d", len(got), mostChangesTold)
		}
	})
}

// A recorder from before the field tempo refuses a session file that has it.
func TestAnOlderRecorderArchivesASessionWithATempo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session()
		j.plays(3)
		w.cluster.runs = []jobRun{
			{exitCode: exitRefused, message: "reading /etc/recorder/session.json: unknown field `tempo`"},
			archives(t),
		}
		w.disarm()
		w.wait(5 * second)
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified, "session.yaml has no tempo", "status.tempo has it")
		if len(w.cluster.runs) != 0 {
			t.Error("no second Job started")
		}
		if got := tempoLog(w.session(t).Tempo); got != "" {
			t.Errorf("the second Job got the tempo %q, want none", got)
		}
		j.expectTempo("72000:120/4@6.1")
	})
}

// The clock changed, stopped, and started again while no operator ran.
func TestATempoFromWhileTheOperatorWasAway(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	held := []recording.TempoChange{{Frame: 48_000, Tempo: rock, StartAt: firstStart, Bar: 1, Beat: 1}}
	changes := []conductorChange{
		changeAt(0, firstStart, 0, 1, rock), changeAt(20, firstStart, 10, 1, meter(60, 4, 4)),
		endAt(40, firstStart), changeAt(45, secondStart, 0, 1, rock),
	}
	for _, c := range []struct {
		name string
		now  float64
	}{{"after 20 seconds", 65}, {"after 90 seconds", 135}} {
		t.Run(c.name, func(t *testing.T) {
			j := jam{conductorState{State: conductorRunning, Bar: barAt(c.now-1, int(c.now-46)/2), Changes: changes}, new(filesFrom(1, c.now)), 48_000, false}
			const want = "48000:120/4@1.1 912000:60/4@10.1 until 1872000 2112000:120/4@0.1 again"
			if got := tempoLog(j.tempo(held)); got != want {
				t.Errorf("the entries are\n%q, want\n%q", got, want)
			}
		})
	}
}

// The session ends while no operator runs.
func TestATempoOfASessionThatEndsWhileTheOperatorIsAway(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session()
		j.plays(3)
		w.stop()
		j.says(func(state *conductorState) {
			state.Changes = append(slices.Clone(state.Changes), changeAt(float64(2*j.bar), state.Run, j.bar, 1, meter(60, 4, 4)))
			state.Bar = barAt(float64(2*j.bar), j.bar)
		})
		w.wait(4 * second)
		j.saved()
		w.cluster.lingers[recorderKey] = true
		w.disarm()
		w.run(t)
		w.wait(5 * second)
		w.api.remove(podsKind, recorderKey)
		w.wait(second)
		const want = "72000:120/4@6.1 360000:60/4@9.1"
		j.expectTempo(want)
		if got := tempoLog(w.session(t).Tempo); got != want {
			t.Errorf("the archive got the tempo %q, want %q", got, want)
		}
	})
}

// The recorder lost 1,000 frames more than it counted when the clock of the
// interface began anew at second 9, in the third beat of bar 4.
func TestTheBarsAfterALostStretchOfSound(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	anew := changeAt(9, firstStart, 4, 3, rock)
	anew.NewClock, anew.Position = true, 5
	files := filesFrom(1, 12)
	files.Frame -= 1000
	held := []recording.TempoChange{{Frame: 48_000, Tempo: rock, StartAt: firstStart, Bar: 1, Beat: 1}}
	said := conductorState{State: conductorRunning, Changes: []conductorChange{changeAt(0, firstStart, 0, 1, rock), anew},
		Bar: &conductorBar{Number: 5, Position: 5 + 48_000, Nanoseconds: machineZero + 10e9}}
	entries := jam{said, &files, 48_000, false}.tempo(held)

	// Bar 5 begins at second 10 of the jam, which is second 9 of the files.
	const heard = 9*48_000 - 1000
	last := entries[len(entries)-1]
	beats := float64((5-last.Bar)*4 - (last.Beat - 1))
	if counted := float64(last.Frame) + beats*24_000; counted != heard {
		t.Errorf("bar 5 is at the frame %d, and by %q at %.0f, which is %.1f ms away", heard, tempoLog(entries), counted, (counted-heard)/48)
	}
}

// The recorder lost 1,000 frames when the clock of the interface began anew at second 9,
// and the operator was away then. It comes back after a while, and places the bars after
// the break all the same.
func TestTheBarsAfterABreakWhileTheOperatorWasAway(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	held := []recording.TempoChange{{Frame: 48_000, Tempo: rock, StartAt: firstStart, Bar: 1, Beat: 1}}
	for _, now := range []float64{30, 68, 71, 130, 1800} {
		t.Run(fmt.Sprintf("back at second %v", now), func(t *testing.T) {
			anew := changeAt(9, firstStart, 4, 3, rock)
			anew.NewClock, anew.Position = true, 5
			files := filesFrom(1, now)
			files.Frame -= 1000
			files.follow(nil, 48_000)
			bar := barAt(now-2, int(now/2)-1)
			bar.Position = uint64(5 + (now-2-9)*48_000)
			said := conductorState{State: conductorRunning, Bar: bar, Changes: []conductorChange{changeAt(0, firstStart, 0, 1, rock), anew}}
			const want = "48000:120/4@1.1 383000:120/4@4.3"
			if got := tempoLog(jam{said, &files, 48_000, true}.tempo(held)); got != want {
				t.Errorf("the entries are %q, want %q", got, want)
			}
		})
	}
}

// The same with the whole operator. A lost stretch of 20 milliseconds is 960 frames.
func TestABreakWhileTheOperatorWasAwayIsInTheStatus(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session()
		j.plays(3)
		w.stop()
		broke := j.bar
		j.saves = j.saves.Add(20 * time.Millisecond)
		j.says(func(state *conductorState) {
			anew := changeAt(float64(2*broke), state.Run, broke, 1, state.Tempo)
			anew.NewClock, anew.Position = true, 5
			state.Changes = append(slices.Clone(state.Changes), anew)
		})
		w.wait(90 * second)
		j.bar += 45
		j.says(func(state *conductorState) {
			state.Bar = barAt(float64(2*j.bar), j.bar)
			state.Bar.Position = 5 + 90*48_000
		})
		j.saved()
		j.expectTempo("72000:120/4@6.1")
		w.run(t)
		w.wait(second)
		j.saved()
		w.wait(2 * second)
		j.expectTempo("72000:120/4@6.1 359040:120/4@9.1")
	})
}

// The break moved nothing. Half an hour later, two losses of 3 milliseconds add up to more
// than an entry needs, and they say nothing about the old break.
func TestSmallLossesLongAfterABreakAddNoEntryThere(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	held := []recording.TempoChange{{Frame: 48_000, Tempo: rock, StartAt: firstStart, Bar: 1, Beat: 1}}
	anew := changeAt(9, firstStart, 4, 3, rock)
	anew.NewClock, anew.Position = true, 5
	bar := barAt(1798, 899)
	bar.Position = 5 + (1798-9)*48_000
	said := conductorState{State: conductorRunning, Bar: bar, Changes: []conductorChange{changeAt(0, firstStart, 0, 1, rock), anew}}
	for name, heardFrom := range map[string]float64{"the operator was always there": 1, "it came back after the break": 600} {
		t.Run(name, func(t *testing.T) {
			first, second, files := filesFrom(1, heardFrom), filesFrom(1, 1700), filesFrom(1, 1800)
			second.Frame -= 144
			files.Frame -= 2 * 144
			first.follow(nil, 48_000)
			second.follow(&first, 48_000)
			files.follow(&second, 48_000)
			if got, want := tempoLog(jam{said, &files, 48_000, true}.tempo(held)), "48000:120/4@1.1"; got != want {
				t.Errorf("the entries are %q, want %q", got, want)
			}
		})
	}
}

// Nobody can tell where the first tempo of a session was. What came later isn't its
// first one then.
func TestATempoThatNobodyCanTellDoesntComeBack(t *testing.T) {
	t.Parallel()
	rock, slow := meter(120, 4, 4), meter(60, 4, 4)
	anew := func(c conductorChange) conductorChange {
		c.NewClock, c.Position = true, 5
		return c
	}
	changes := []conductorChange{
		changeAt(0, firstStart, 0, 1, rock), anew(changeAt(9, firstStart, 4, 3, rock)),
		changeAt(20, firstStart, 10, 1, slow), anew(changeAt(95, firstStart, 28, 4, slow)),
	}
	bar := &conductorBar{Number: 31, Position: 5 + 9*48_000, Nanoseconds: machineZero + 104e9}
	said := conductorState{State: conductorRunning, Bar: bar, Changes: changes}
	cases := []struct {
		name string
		// began is the second of the jam at which the files began.
		began float64
		want  string
	}{
		{"the session has the first tempo too", 1, ""},
		{"the session began after the change", 50, "2208000:60/4@29.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := tempoLog(jam{said: said, files: new(filesFrom(c.began, 105)), rate: 48_000}.tempo(nil)); got != c.want {
				t.Errorf("the entries are %q, want %q", got, c.want)
			}
		})
	}
}

// The first clock of a session started and stopped before anybody noted its bars, and
// the interface had a new clock before the second start.
func TestASecondStartAfterOneThatNobodyNoted(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	second := changeAt(90, secondStart, 0, 1, rock)
	second.NewClock, second.Position = true, 5
	said := conductorState{State: conductorRunning, Bar: &conductorBar{Position: 5, Nanoseconds: second.Nanoseconds},
		Changes: []conductorChange{changeAt(0, firstStart, 0, 1, rock), endAt(80, firstStart), second}}
	cases := []struct {
		name  string
		began float64
		want  string
	}{
		{"the session has bars of the first start", 10, ""},
		{"the session began in the last bar of the first start", 79, "528000:120/4@0.1 again"},
		{"the session began between the two", 85, "240000:120/4@0.1 again"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := tempoLog(jam{said: said, files: new(filesFrom(c.began, 91)), rate: 48_000}.tempo(nil)); got != c.want {
				t.Errorf("the entries are %q, want %q", got, c.want)
			}
		})
	}
}

// The interface had a new clock in the session. After its end, somebody stops the clock
// while the recorder still writes, or when its pod is gone.
func TestAStopAfterTheEndOfTheSession(t *testing.T) {
	t.Parallel()
	for _, isGone := range []bool{false, true} {
		t.Run(fmt.Sprintf("the recorder is gone: %v", isGone), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				j := w.jam(t, 5)
				j.session()
				j.plays(3)
				j.says(func(state *conductorState) {
					anew := changeAt(float64(2*j.bar), state.Run, j.bar, 1, state.Tempo)
					anew.NewClock, anew.Position = true, 5
					state.Changes = append(slices.Clone(state.Changes), anew)
					state.Bar = &conductorBar{Number: j.bar, Position: 5, Nanoseconds: anew.Nanoseconds}
				})
				j.wait(second)
				const want = "72000:120/4@6.1"
				j.expectTempo(want)
				w.cluster.lingers[recorderKey] = !isGone
				w.disarm()
				j.says(func(state *conductorState) {
					end := endAt(j.now(), state.Run)
					end.Position = 5 + 48_000
					state.State, state.Changes = conductorStopped, append(slices.Clone(state.Changes), end)
				})
				w.wait(second)
				if !isGone {
					w.api.remove(podsKind, recorderKey)
					w.wait(second)
				}
				if got := tempoLog(w.session(t).Tempo); !strings.HasPrefix(got, want) {
					t.Errorf("the archive got the tempo %q, want %q", got, want)
				}
			})
		})
	}
}

// The interface was silent twice. The first time cost 2 milliseconds, which is no entry,
// and the second one 8. Only the bars after the second one move.
func TestALaterBreakDoesntMoveTheBarsBeforeIt(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	anew := func(seconds float64, bar int, position uint64) conductorChange {
		c := changeAt(seconds, firstStart, bar, 1, rock)
		c.NewClock, c.Position = true, position
		return c
	}
	held := []recording.TempoChange{{Frame: 48_000, Tempo: rock, StartAt: firstStart, Bar: 1, Beat: 1}}
	changes := []conductorChange{changeAt(0, firstStart, 0, 1, rock), anew(10, 5, 5), anew(20, 10, 900)}
	files := filesFrom(1, 21)
	files.Frame -= 96 + 384
	said := conductorState{State: conductorRunning, Bar: &conductorBar{Number: 10, Position: 900, Nanoseconds: machineZero + 20e9}, Changes: changes}
	if got, want := tempoLog(jam{said: said, files: &files, rate: 48_000}.tempo(held)), "48000:120/4@1.1 911520:120/4@10.1"; got != want {
		t.Errorf("the entries are %q, want %q", got, want)
	}
}

// The interface is silent for 20 milliseconds, and the tempo changes at its new clock.
// The last line of the recorder is from before that, so it doesn't know what is missing.
func TestATempoThatChangesAtABreak(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// isEnded is true when somebody ends the session before the next line.
		isEnded bool
		want    string
	}{
		{"the recorder says the next line", false, "72000:120/4@6.1 383040:90/4@9.2"},
		{"the session ends before that", true, "72000:120/4@6.1 384000:90/4@9.2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				j := w.jam(t, 5)
				j.session()
				j.plays(3)
				at := float64(2 * j.bar)
				j.says(func(state *conductorState) { state.Bar = barAt(at, j.bar) })
				j.wait(600 * time.Millisecond)
				j.says(func(state *conductorState) {
					anew := changeAt(at+0.5, state.Run, j.bar, 2, meter(90, 4, 4))
					anew.NewClock, anew.Position = true, 5
					state.Tempo, state.Changes = anew.Tempo, append(slices.Clone(state.Changes), anew)
				})
				if c.isEnded {
					w.cluster.lingers[recorderKey] = true
					w.disarm()
					w.wait(100 * time.Millisecond)
					w.api.remove(podsKind, recorderKey)
					w.wait(100 * time.Millisecond)
					if got := tempoLog(w.session(t).Tempo); got != c.want {
						t.Errorf("the archive got the tempo %q, want %q", got, c.want)
					}
					return
				}
				j.expectTempo("72000:120/4@6.1")
				j.saves = j.saves.Add(20 * time.Millisecond)
				j.wait(400 * time.Millisecond)
				j.saved()
				j.wait(second)
				j.expectTempo(c.want)
			})
		})
	}
}

// The recorder's line has the sound that is missing already, but it is from before the
// new clock. Another break can follow, so the new clock is placed at once. The tempo
// after it waits.
func TestANewClockAloneDoesNotWait(t *testing.T) {
	t.Parallel()
	rock := meter(120, 4, 4)
	anew := changeAt(18, firstStart, 9, 1, rock)
	anew.NewClock = true
	changes := []conductorChange{changeAt(0, firstStart, 0, 1, rock), anew, changeAt(19, firstStart, 9, 3, meter(60, 4, 4))}
	held := []recording.TempoChange{{Frame: 48_000, Tempo: rock, StartAt: firstStart, Bar: 1, Beat: 1}}
	files := filesFrom(1.02, 17.95)
	got := jam{conductorState{State: conductorRunning, Changes: changes}, &files, 48_000, true}.tempo(held)
	if want := "48000:120/4@1.1 815040:120/4@9.1"; tempoLog(got) != want {
		t.Errorf("the tempo is %q, want %q", tempoLog(got), want)
	}
}

// The interface is silent for 2 milliseconds, and 22 seconds later for 20. The recorder
// tells the second break 0.4 seconds before the conductor has a new clock for it. The
// bars between the two breaks stay where they are.
func TestTheRecorderTellsABreakBeforeTheConductor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		j := w.jam(t, 5)
		j.session()
		j.plays(3)
		anew := func(position uint64) {
			j.says(func(state *conductorState) {
				c := changeAt(float64(2*j.bar), state.Run, j.bar, 1, state.Tempo)
				c.NewClock, c.Position = true, position
				state.Changes = append(slices.Clone(state.Changes), c)
				state.Bar = &conductorBar{Number: j.bar, Position: position, Nanoseconds: c.Nanoseconds}
			})
		}
		j.saves = j.saves.Add(2 * time.Millisecond)
		anew(5)
		for range 21 {
			j.wait(second)
			j.saved()
		}
		j.wait(600 * time.Millisecond)
		j.bar += 11
		j.saves, j.gaps = j.saves.Add(20*time.Millisecond), 1
		j.saved()
		j.expectTempo("72000:120/4@6.1")
		j.wait(400 * time.Millisecond)
		anew(900)
		j.wait(second)
		j.saved()
		j.wait(second)
		j.expectTempo("72000:120/4@6.1 1414944:120/4@20.1")
	})
}
