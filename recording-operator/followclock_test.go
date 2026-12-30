package main

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const clockName = "band"

func clocking(r *recording.Recorder) {
	r.Spec.Clock = &recording.Clock{Name: clockName, Playback: "computer"}
}

// followed is a Recorder, the follow-clock of its pod, and what that says.
type followed struct {
	*world
	conductor *fakeConductor
	stop      func()
}

func follow(t *testing.T, changes ...func(*recording.Recorder)) *followed {
	t.Helper()
	w := newWorld(t)
	w.api.put(recordersKind, practice(append([]func(*recording.Recorder){clocking}, changes...)...))
	return &followed{w, w.recorders.conductor, w.followClock(t)}
}

// set changes spec.clock as the keys do.
func (f *followed) set(act func(clock object)) {
	f.setRecorder(func(spec object) { act(spec["clock"].(object)) })
}

func (f *followed) start() string {
	at := time.Now().UTC().Format(time.RFC3339Nano)
	f.set(func(clock object) { clock["startAt"] = at })
	return at
}

func (f *followed) says(t *testing.T) conductorState {
	t.Helper()
	line, _ := f.conductor.program().line()
	state, err := readConductorState(line)
	if err != nil {
		t.Fatalf("reading the state: %v", err)
	}
	return state
}

func (f *followed) expectCommands(t *testing.T, want ...string) {
	t.Helper()
	if got := f.conductor.commands(); !slices.Equal(got, want) {
		t.Errorf("the conductor got\n%s, want\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (f *followed) expectState(t *testing.T, state, reason string) {
	t.Helper()
	if got := f.says(t); got.State != state || got.Reason != reason {
		t.Errorf("follow-clock says %+v, want %s with the reason %q", got, state, reason)
	}
}

func startCommand(at, tempo string) string {
	return `{"do":"start","run":"` + at + `",` + tempo + `}`
}

const usualTempo = `"beatsPerMinute":100,"beats":4,"unit":4`

func TestAStartATempoAndAStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		f.expectCommands(t)
		at := f.start()
		f.expectState(t, conductorRunning, "")
		f.set(func(clock object) { clock["beatsPerMinute"], clock["beats"], clock["unit"] = 180, 6, 8 })
		f.set(func(clock object) { delete(clock, "startAt") })
		f.expectState(t, conductorStopping, "")
		f.wait(time.Minute)
		f.conductor.ends()
		f.wait(second)
		f.expectState(t, conductorStopped, "")
		f.expectCommands(t, startCommand(at, usualTempo), `{"do":"change","beatsPerMinute":180,"beats":6,"unit":8}`, `{"do":"stop"}`)
	})
}

func TestAStopWithoutTheRestOfTheBar(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		acts []func(clock object)
		want []string
	}{
		{"at once", []func(object){func(c object) { delete(c, "startAt"); c["stopImmediately"] = true }}, []string{`{"do":"stop","now":true}`}},
		{"after a stop that waits", []func(object){func(c object) { delete(c, "startAt") }, func(c object) { c["stopImmediately"] = true }}, []string{`{"do":"stop"}`, `{"do":"stop","now":true}`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := follow(t)
				at := f.start()
				for _, act := range c.acts {
					f.set(act)
				}
				f.expectState(t, conductorStopped, "")
				f.expectCommands(t, append([]string{startCommand(at, usualTempo)}, c.want...)...)
			})
		})
	}
}

// Somebody presses the key twice while the bar plays to its end.
func TestAStartWhileTheClockStops(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		first := f.start()
		f.set(func(clock object) { delete(clock, "startAt") })
		second := f.start()
		f.wait(20 * time.Second)
		f.expectCommands(t, startCommand(first, usualTempo), `{"do":"stop"}`)
		f.conductor.ends()
		f.wait(time.Second)
		f.expectState(t, conductorRunning, "")
		f.expectCommands(t, startCommand(first, usualTempo), `{"do":"stop"}`, startCommand(second, usualTempo))
	})
}

func TestAnotherStartWhileTheClockRunsChangesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		first := f.start()
		f.start()
		f.conductor.change(func() {
			f.conductor.state = conductorState{State: conductorStopped, Run: first, Reason: "SinkLost", Message: "gone"}
		})
		f.wait(time.Minute)
		f.expectState(t, conductorStopped, "SinkLost")
		f.expectCommands(t, startCommand(first, usualTempo))
	})
}

// A clock must not start because a machine did.
func TestAStartThatIsNotOfThePresent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		age    time.Duration
		reason string
	}{
		{"yesterday", 24 * time.Hour, reasonStartExpired},
		{"a moment too old", 11 * second, reasonStartExpired},
		{"an hour from now, by a clock that is wrong", -time.Hour, reasonStartTooEarly},
		{"a clock that is a little ahead", -8 * second, ""},
		{"a pod that took a while", 8 * second, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := follow(t, clocking, startsAt(c.age))
				f.wait(2 * time.Hour)
				state := conductorRunning
				if c.reason != "" {
					state = conductorStopped
				}
				f.expectState(t, state, c.reason)
				want := stored[recording.Recorder](t, f.api, recordersKind, practiceKey).Spec.Clock.StartAt
				if got := f.says(t).Run; got != want {
					t.Errorf("the state is about the start %q, want %q", got, want)
				}
			})
		})
	}
}

func TestATimeThatCantBeReadIsRefused(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t, func(r *recording.Recorder) { r.Spec.Clock.StartAt = "now" })
		f.expectState(t, conductorStopped, reasonStartRefused)
		f.start()
		f.expectState(t, conductorRunning, "")
	})
}

func TestAStartThatFails(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		f.conductor.change(func() { f.conductor.fails = "SinkMissing" })
		f.start()
		f.wait(time.Minute)
		f.expectState(t, conductorStopped, "SinkMissing")
		f.conductor.change(func() { f.conductor.fails = "" })
		f.wait(time.Minute)
		f.expectState(t, conductorStopped, "SinkMissing")
		f.start()
		f.expectState(t, conductorRunning, "")
	})
}

func TestAStartThatTheConductorRefuses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		f.conductor.change(func() { f.conductor.refuses = "beatsPerMinute: got 500, want 40 to 480" })
		f.start()
		f.expectState(t, conductorStopped, reasonStartRefused)
		if got := f.says(t).Message; !strings.Contains(got, "got 500") {
			t.Errorf("the message is %q, want the conductor's words", got)
		}
	})
}

// The conductor goes on when this container starts again, and gets no second start.
func TestFollowClockStartsAgainWhileTheClockRuns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		at := f.start()
		f.stop()
		f.followClock(t)
		f.expectState(t, conductorRunning, "")
		f.set(func(clock object) { clock["beatsPerMinute"] = 90 })
		f.wait(time.Hour)
		f.expectCommands(t, startCommand(at, usualTempo), `{"do":"change","beatsPerMinute":90,"beats":4,"unit":4}`)
	})
}

// A tempo can change while nobody tells the conductor.
func TestATempoThatChangesBetweenTwoConnections(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		at := f.start()
		f.conductor.change(func() { f.conductor.down = true })
		f.set(func(clock object) { clock["beatsPerMinute"] = 90 })
		f.expectState(t, conductorConnecting, "")
		f.conductor.change(func() { f.conductor.down = false })
		f.wait(2 * second)
		f.expectState(t, conductorRunning, "")
		f.expectCommands(t, startCommand(at, usualTempo), `{"do":"change","beatsPerMinute":90,"beats":4,"unit":4}`)
	})
}

func TestTheConductorStartsAgain(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		before        func(f *followed)
		state, reason string
		starts        int
	}{
		{"while the clock runs", func(f *followed) { f.start() }, conductorStopped, reasonConductorRestarted, 1},
		{"after a fault", func(f *followed) { f.conductor.change(func() { f.conductor.fails = "SinkMissing" }); f.start() }, conductorStopped, "SinkMissing", 1},
		{"after a stop", func(f *followed) {
			f.start()
			f.set(func(c object) { delete(c, "startAt") })
			f.conductor.ends()
			f.wait(second)
		}, conductorStopped, "", 1},
		{"before the first start", func(*followed) {}, conductorStopped, "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := follow(t)
				c.before(f)
				f.conductor.restart()
				f.wait(3 * second)
				f.expectState(t, c.state, c.reason)
				starts := 0
				for _, command := range f.conductor.commands() {
					starts += strings.Count(command, `"start"`)
				}
				if starts != c.starts {
					t.Errorf("the conductor got %d starts, want %d", starts, c.starts)
				}
			})
		})
	}
}

// The start arrives while there is no connection. It is good for ten seconds.
func TestAStartThatWaitsForTheConductor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		wait   time.Duration
		state  string
		reason string
	}{
		{"for a moment", 5 * second, conductorRunning, ""},
		{"for too long", 15 * second, conductorStopped, reasonStartExpired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := follow(t)
				f.conductor.change(func() { f.conductor.down = true })
				synctest.Wait()
				f.start()
				f.wait(c.wait)
				f.expectState(t, conductorConnecting, "")
				f.conductor.change(func() { f.conductor.down = false })
				f.wait(2 * second)
				f.expectState(t, c.state, c.reason)
			})
		})
	}
}

// Somebody pressed the key in the last bar, and the conductor's container ended.
func TestAStartThatWaitedForAConductorThatWasGone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		first := f.start()
		f.set(func(clock object) { delete(clock, "startAt") })
		f.start()
		f.conductor.change(func() { f.conductor.state, f.conductor.down = conductorState{State: conductorStopped}, true })
		f.wait(5 * time.Minute)
		f.conductor.change(func() { f.conductor.down = false })
		f.wait(3 * second)
		f.expectCommands(t, startCommand(first, usualTempo), `{"do":"stop"}`)
		f.expectState(t, conductorStopped, reasonStartExpired)
	})
}

// The operator and the screen read the same line, and end the connection at one that
// is too long.
func TestTheLongestStateIsALineThatBothReadersTake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		const run = "2026-12-29T20:14:07.123456789+01:00"
		widest := conductorChange{
			Run: run, Bar: math.MaxInt32, Beat: 16, Position: math.MaxUint64, Nanoseconds: math.MaxUint64, SampleRate: 768_000, NewClock: true,
			Tempo: recording.Tempo{BeatsPerMinute: 200.00000000000003, Beats: 16, Unit: 16},
		}
		f.conductor.change(func() {
			f.conductor.state = conductorState{State: conductorStopping, Run: run, Reason: reasonStartExpired, Message: strings.Repeat("x", 4096), Tempo: widest.Tempo, Changes: slices.Repeat([]conductorChange{widest}, 1000)}
		})
		f.wait(second)
		line, _ := f.conductor.program().line()
		var operator conductorState
		var screen clockLine
		stream := lineStream{transport: answers{http.StatusOK, string(line)}, address: "conductor", path: "/state", silence: clockSilence}
		err := stream.follow(t.Context(), func(line []byte) error {
			var ofOperator, ofScreen error
			operator, ofOperator = readConductorState(line)
			screen, ofScreen = readClockLine(line)
			return errors.Join(ofOperator, ofScreen)
		})
		if len(operator.Changes) != mostChangesTold || screen.State != clockStopping {
			t.Errorf("of %d bytes, the operator read %d changes and the screen the state %q: %v", len(line), len(operator.Changes), screen.State, err)
		}
		t.Logf("the longest line has %d of %d bytes", len(line), maxLine)
	})
}

func TestAConductorThatHangs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		f.conductor.change(func() { f.conductor.silent = true })
		f.wait(conductorSilence + 2*conductorRetry)
		f.expectState(t, conductorConnecting, "")
		if f.conductor.dials < 2 {
			t.Errorf("there were %d connections, want a new one", f.conductor.dials)
		}
	})
}

func TestARecorderThatGoesStopsTheClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := follow(t)
		at := f.start()
		f.api.remove(recordersKind, practiceKey)
		f.wait(second)
		f.expectCommands(t, startCommand(at, usualTempo), `{"do":"stop"}`)
	})
}

func TestNothingStartsBeforeTheRecorderIsRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) { a.forbidden[recordersKind] = true })
		w.followClock(t)
		f := &followed{world: w, conductor: w.recorders.conductor}
		f.expectState(t, conductorConnecting, "")
		f.expectCommands(t)
	})
}

func TestTheStateIsOnlyRead(t *testing.T) {
	t.Parallel()
	program := newClockFollower(nil, nil)
	for _, c := range []struct {
		method, path string
		want         int
	}{{http.MethodPost, "/state", http.StatusMethodNotAllowed}, {http.MethodGet, "/", http.StatusNotFound}} {
		t.Run(c.method+c.path, func(t *testing.T) {
			answer := httptest.NewRecorder()
			program.ServeHTTP(answer, httptest.NewRequest(c.method, c.path, nil))
			if answer.Code != c.want {
				t.Errorf("the status is %d, want %d", answer.Code, c.want)
			}
		})
	}
}

// The files in recorder/testdata are examples of everything that passes between the
// two programs. The conductor's tests read them too.
func TestTheCommandsAreTheOnesOfTheExamples(t *testing.T) {
	t.Parallel()
	for _, line := range strings.Split(strings.TrimSpace(readTestdata(t, "conduct-commands.jsonl")), "\n") {
		t.Run(line, func(t *testing.T) {
			var command conductorCommand
			if err := json.Unmarshal([]byte(line), &command); err != nil {
				t.Fatalf("decoding the example: %v", err)
			}
			if got, _ := json.Marshal(command); string(got) != line {
				t.Errorf("follow-clock would send %s", got)
			}
		})
	}
}

func TestTheStatesOfTheExamples(t *testing.T) {
	t.Parallel()
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(readTestdata(t, "conduct-state.jsonl")), "\n") {
		if strings.Contains(line, "refused") {
			continue
		}
		state, err := readConductorState([]byte(line))
		if err != nil {
			t.Fatalf("reading %s: %v", line, err)
		}
		status := state.status()
		got = append(got, strings.TrimSpace(strings.Join([]string{state.State, status.StartAt, status.Reason}, " ")))
		if status.Running != (status.BeatsPerMinute > 0) {
			t.Errorf("the status of %s is %+v, want a tempo exactly while the clock runs", line, status)
		}
	}
	const run = " 2026-12-29T20:14:07Z"
	want := []string{"stopped", "stopped", "starting" + run, "running" + run, "running" + run, "running" + run, "stopping" + run, "stopped 2026-12-29T20:31:40Z SinkMissing"}
	if !slices.Equal(got, want) {
		t.Errorf("the states are\n%q, want\n%q", got, want)
	}
}
