package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"math"
	"net"
	"net/http"
	"os"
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

func (f *followed) says(t *testing.T) conductorState {
	t.Helper()
	line, _ := f.conductor.program().line()
	state, err := readConductorState(line)
	if err != nil {
		t.Fatalf("reading the state: %v", err)
	}
	return state
}

func startCommand(at, tempo string) string {
	return `{"do":"start","run":"` + at + `",` + tempo + `}`
}

const usualTempo = `"beatsPerMinute":100,"beats":4,"unit":4`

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

// silentConn is a connection to a conductor that takes every line.
type silentConn struct{ net.Conn }

func (silentConn) Write(line []byte) (int, error)   { return len(line), nil }
func (silentConn) SetWriteDeadline(time.Time) error { return nil }

// The Rust tests read the same file. Each case is a sequence of what the Recorder and
// the conductor said, with what follow-clock logged and what it told the operator.
func TestTheFakeFollowClockAnswersAsTheProgram(t *testing.T) {
	t.Parallel()
	file, err := os.Open("control/testdata/answers.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	cases := bufio.NewScanner(file)
	cases.Buffer(nil, 1<<20)
	for cases.Scan() {
		var c struct {
			Seed  uint64
			Steps []struct {
				At           time.Time
				Recorder     json.RawMessage
				Line         *string
				Lost, Failed bool
				Log          []string
				State        string
			}
		}
		if err := json.Unmarshal(cases.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		synctest.Test(t, func(t *testing.T) {
			var log []string
			f := newClockFollower(nil, func(line string) { log = append(log, line) })
			f.conn = silentConn{}
			for i, step := range c.Steps {
				time.Sleep(time.Until(step.At))
				failed := false
				switch {
				case step.Line != nil:
					failed = f.hearConductor([]byte(*step.Line)) != nil
				case step.Recorder != nil:
					var r *recording.Recorder
					if err := json.Unmarshal(step.Recorder, &r); err != nil {
						t.Fatal(err)
					}
					f.hearRecorder(r)
				}
				if step.Lost || failed {
					f.said = nil
				}
				line, _ := f.line()
				if state := strings.TrimSuffix(string(line), "\n"); failed != step.Failed || !slices.Equal(log, step.Log) || state != step.State {
					t.Fatalf("seed %d, step %d: failed %t, the log %q, and the state %s, want %t, %q, and %s", c.Seed, i, failed, log, state, step.Failed, step.Log, step.State)
				}
				log = nil
			}
		})
	}
	if err := cases.Err(); err != nil {
		t.Fatal(err)
	}
}
