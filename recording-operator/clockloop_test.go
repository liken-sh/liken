package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const aMinorAnd = `{"do":"loop","bars":[[[9,9,3,7,0]],[[0,4,4,7,0],[7,7,4,7,0]],[]]}`

func looping(bars ...string) func(*recording.Recorder) {
	return func(r *recording.Recorder) { r.Spec.Clock.Loop = &recording.Loop{Bars: bars} }
}

func (f *followed) setLoop(act func(loop object)) {
	f.set(func(clock object) { act(clock["loop"].(object)) })
}

// The conductor has the loop before the first tick, and each change of it.
func TestTheLoopGoesToTheConductor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t, clocking, looping("Am", "C/E G", ""))
		at := f.start()
		f.setLoop(func(loop object) { loop["begins"] = object{"startAt": at, "bar": 7} })
		f.setLoop(func(loop object) {
			loop["learn"] = object{"startAt": at, "bar": 15, "length": 4, "heard": []any{"A5"}}
		})
		f.setLoop(func(loop object) { loop["off"] = true })
		f.setLoop(func(loop object) { delete(loop, "learn") })
		f.setLoop(func(loop object) { delete(loop, "off"); delete(loop, "begins") })
		f.set(func(clock object) { delete(clock, "loop") })
		f.set(func(clock object) { delete(clock, "startAt") })
		begins := strings.TrimSuffix(aMinorAnd, "}") + `,"begins":{"run":"` + at + `","bar":7}`
		f.expectCommands(t, aMinorAnd, startCommand(at, usualTempo), begins+"}",
			begins+`,"learn":{"run":"`+at+`","bar":15,"length":4,"heard":[[[9,9,0,7,0]]]}}`,
			// Somebody can teach a new loop while the old one is off.
			`{"do":"loop","learn":{"run":"`+at+`","bar":15,"length":4,"heard":[[[9,9,0,7,0]]]}}`,
			noLoopLine, aMinorAnd, noLoopLine, `{"do":"stop"}`)
	})
}

func TestALoopAfterARestart(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(t *testing.T, f *followed)
		want []string
	}{
		{"of follow-clock", func(t *testing.T, f *followed) { f.stop(); f.followClock(t) }, []string{aMinorAnd}},
		{"of follow-clock, and the loop went away meanwhile", func(t *testing.T, f *followed) {
			f.stop()
			f.set(func(clock object) { delete(clock, "loop") })
			f.followClock(t)
		}, []string{noLoopLine}},
		{"of the conductor, which forgot it", func(t *testing.T, f *followed) { f.conductor.restart(); f.wait(3 * second) }, []string{aMinorAnd}},
		{"of the conductor, and the loop went away meanwhile", func(t *testing.T, f *followed) {
			f.conductor.change(func() { f.conductor.state, f.conductor.down = conductorState{State: conductorStopped}, true })
			f.wait(second)
			f.set(func(clock object) { delete(clock, "loop") })
			f.conductor.change(func() { f.conductor.down = false })
			f.wait(3 * second)
		}, nil},
		{"of nothing", func(t *testing.T, f *followed) { f.wait(time.Hour) }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := follow(t, clocking, looping("Am", "C/E G", ""))
				at := f.start()
				f.expectCommands(t, aMinorAnd, startCommand(at, usualTempo))
				c.act(t, f)
				f.expectCommands(t, append([]string{aMinorAnd, startCommand(at, usualTempo)}, c.want...)...)
			})
		})
	}
}

// The clock starts without the chords, and says nothing about a refused start.
func TestALoopThatTheConductorRefuses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		f.conductor.change(func() { f.conductor.refusesLoop = "bars: got 33 bars, want at most 32" })
		at := time.Now().UTC().Format(time.RFC3339Nano)
		f.set(func(clock object) { clock["loop"], clock["startAt"] = object{"bars": []any{"Am"}}, at })
		f.wait(time.Minute)
		f.expectState(t, conductorRunning, "")
		f.conductor.change(func() {
			f.conductor.state = conductorState{State: conductorStopped, Run: at}
		})
		f.wait(second)
		f.expectState(t, conductorStopped, "")
		f.expectCommands(t, `{"do":"loop","bars":[[[9,9,3,7,0]]]}`, startCommand(at, usualTempo))
	})
}

// An older or a newer schema can let a name through that this program can't read.
func TestALoopThatNobodyCanRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t, clocking, looping("Am", "H7"))
		at := f.start()
		f.setLoop(func(loop object) { loop["bars"] = []any{"Am"} })
		f.setLoop(func(loop object) { loop["bars"] = []any{"what"} })
		f.expectState(t, conductorRunning, "")
		f.expectCommands(t, startCommand(at, usualTempo), `{"do":"loop","bars":[[[9,9,3,7,0]]]}`, noLoopLine)
	})
	_, err := loopCommand(&recording.Clock{Loop: &recording.Loop{Learn: &recording.Learn{Heard: []string{"", "C G x"}}}})
	if err == nil || !strings.HasPrefix(err.Error(), `reading spec.clock.loop.learn.heard[1]: "x" isn't a chord`) {
		t.Errorf("the error is %v, want the bar and the name", err)
	}
}

// The conductor ends a connection at a line of more than 4096 bytes.
func TestTheLongestLoopIsALineThatTheConductorTakes(t *testing.T) {
	t.Parallel()
	bars := make([]string, 32)
	for i := range bars {
		bars[i] = "Bmaj7/Bb Bmmaj7/Bb"
	}
	begin := recording.LoopBegin{StartAt: "2026-12-29T20:14:07.123456789+01:00", Bar: 8190}
	command, err := loopCommand(&recording.Clock{Loop: &recording.Loop{Bars: bars, Begins: &begin, Learn: &recording.Learn{LoopBegin: begin, Length: 32, Heard: bars}}})
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(command)
	if len(line) >= 4096 {
		t.Errorf("the line has %d bytes, want less than 4096", len(line))
	}
	t.Logf("the longest line has %d bytes", len(line))
}

// midi-operator's programs read the message that the recorder writes. Each has the
// list of examples in its own directory, because its image is built from that.
func TestTheMessagesOfALoopAreTheOnesThatTheSequencersRead(t *testing.T) {
	t.Parallel()
	theirs, err := os.ReadFile("../midi-operator/clock/testdata/loop-messages.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if string(theirs) != readTestdata(t, "loop-messages.jsonl") {
		t.Error("recorder/testdata/loop-messages.jsonl differs from the list in midi-operator/clock/testdata. Change both together")
	}
}
