package main

// The conductor's pod in a test: follow-clock itself, and a program that answers it
// as recorder/CONDUCTOR.md says. That one sends no clock.

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/recording-operator/recording"
)

type fakeConductor struct {
	mu      sync.Mutex
	changed chan struct{}
	state   conductorState
	// got has each line that arrived.
	got []string
	// fails is the reason why each start fails, and refuses the answer to one.
	fails, refuses string
	// refusesLoop is the answer to each loop, and only to that.
	refusesLoop string
	// down refuses the connections and ends the open ones, and silent keeps them
	// without a line.
	down, silent bool
	dials        int

	// follower serves the state to the operator, and is nil until a test runs it.
	follower *clockFollower
	// stop ends the follower.
	stop func()
}

func newFakeConductor() *fakeConductor {
	return &fakeConductor{changed: make(chan struct{}), state: conductorState{State: conductorStopped}}
}

func (f *fakeConductor) change(act func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	act()
	close(f.changed)
	f.changed = make(chan struct{})
}

func (f *fakeConductor) dial(context.Context) (net.Conn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dials++
	if f.down {
		return nil, &net.OpError{Op: "dial", Net: "unix", Err: syscall.ECONNREFUSED}
	}
	here, there := net.Pipe()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		f.obey(there)
	}()
	go f.speak(there, ended)
	return here, nil
}

func (f *fakeConductor) speak(conn net.Conn, ended <-chan struct{}) {
	defer func() { _ = conn.Close() }()
	for {
		f.mu.Lock()
		line, _ := json.Marshal(f.state)
		changed, down, silent := f.changed, f.down, f.silent
		if f.refuses != "" && len(f.got) > 0 {
			line = []byte(`{"refused":"` + f.refuses + `"}`)
		}
		f.mu.Unlock()
		if down {
			return
		}
		if !silent {
			if _, err := conn.Write(append(line, '\n')); err != nil {
				return
			}
		}
		select {
		case <-changed:
		case <-time.After(10 * time.Second):
		case <-ended:
			return
		}
	}
}

func (f *fakeConductor) obey(conn net.Conn) {
	lines := bufio.NewScanner(conn)
	for lines.Scan() {
		var command conductorCommand
		_ = json.Unmarshal(lines.Bytes(), &command)
		f.change(func() {
			f.got = append(f.got, lines.Text())
			f.act(command)
		})
		if command.Do == "loop" && f.refusesLoop != "" {
			answer, _ := json.Marshal(map[string]string{"refused": f.refusesLoop, "do": "loop"})
			go func() { _, _ = conn.Write(append(answer, '\n')) }() // A pipe has no buffer.
		}
	}
}

func (f *fakeConductor) act(command conductorCommand) {
	if f.refuses != "" {
		return
	}
	switch command.Do {
	case "start":
		if f.state.isBusy() || command.Run == f.state.Run {
			return
		}
		f.state = conductorState{State: conductorRunning, Run: command.Run, Loop: f.state.Loop, Tempo: *command.Tempo, Bar: &conductorBar{Position: 48000, Nanoseconds: 1}}
		if f.fails != "" {
			f.state = conductorState{State: conductorStopped, Run: command.Run, Reason: f.fails, Message: "PipeWire has no node named mixer"}
		}
	case "change":
		if f.state.isBusy() {
			f.state.Tempo = *command.Tempo
		}
	case "loop":
		f.state.Loop = f.refusesLoop == "" && (len(command.Bars) > 0 || command.Learn != nil)
	case "stop":
		if f.state.isBusy() {
			f.state.State = conductorStopping
		}
		if command.Now {
			f.state.State = conductorStopped
		}
	}
}

// ends is the end of the bar in which the clock stops.
func (f *fakeConductor) ends() { f.change(func() { f.state.State = conductorStopped }) }

func (f *fakeConductor) program() *clockFollower {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.follower
}

// restart is what the kubelet does with a container that crashed.
func (f *fakeConductor) restart() {
	f.change(func() { f.state, f.down = conductorState{State: conductorStopped}, true })
	time.Sleep(time.Second / 10)
	f.change(func() { f.down = false })
}

func (f *fakeConductor) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

// followClock runs follow-clock for the Recorder practice until the test ends or
// calls the result.
func (w *world) followClock(t *testing.T) (stop func()) {
	t.Helper()
	client, err := dynamic.NewForConfig(w.api.server.Config())
	if err != nil {
		t.Fatalf("building the dynamic client: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	conductor, done := w.recorders.conductor, make(chan struct{})
	program := newClockFollower(conductor.dial, func(string) {})
	conductor.change(func() { conductor.follower = program })
	go func() {
		defer close(done)
		if err := program.run(ctx, client, namespace, recorderName, newPipeListener()); err != nil {
			t.Errorf("follow-clock ended: %v", err)
		}
	}()
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	conductor.change(func() { conductor.stop = stop })
	w.wait(second)
	return stop
}

// startsAt sets spec.clock.startAt to a time around now.
func startsAt(age time.Duration) func(*recording.Recorder) {
	return func(r *recording.Recorder) {
		r.Spec.Clock.StartAt = time.Now().Add(-age).UTC().Format(time.RFC3339Nano)
	}
}

func isConductor(address string) bool { return strings.Contains(address, "-conductor") }
