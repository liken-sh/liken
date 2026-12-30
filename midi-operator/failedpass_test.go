package main

import (
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// A pass that fails runs again after half a minute in the matcher, and after ten
// seconds on a machine.
func TestAWriteThatFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.refuseStatus = 1 << 30
		w.declare("keys-to-synth", keysSelector, synthSelector)
		matcherLog, nodeLog := &apiservertest.Log{}, &apiservertest.Log{}
		w.report = linesTo(matcherLog)
		w.startMatcher(t)
		w.report = linesTo(nodeLog)
		w.startNode(t, stage, w.router)
		time.Sleep(time.Hour - time.Minute)
		for name, log := range map[string]*apiservertest.Log{"the matcher": matcherLog, "the node": nodeLog} {
			if lines := failures(log); len(lines) == 0 || len(lines) > 4 {
				t.Errorf("%s logged %d failures in an hour, want one for each object: %q", name, len(lines), lines)
			}
		}
		w.api.mu.Lock()
		w.api.refuseStatus = 0
		w.api.mu.Unlock()
		time.Sleep(2 * time.Minute)
		for log, want := range map[*apiservertest.Log]string{matcherLog: "matching the MidiConnections works again, ", nodeLog: "connecting the MIDI ports works again, "} {
			if lines := log.Lines(); !strings.HasPrefix(lines[len(lines)-1], want) {
				t.Errorf("the last line is %q, want one that begins with %q", lines[len(lines)-1], want)
			}
		}
	})
}

func linesTo(log *apiservertest.Log) func(string) {
	return func(line string) { _, _ = io.WriteString(log, line+"\n") }
}

func failures(log *apiservertest.Log) []string {
	return slices.DeleteFunc(log.Lines(), func(line string) bool { return !strings.Contains(line, "503") })
}

// A machine writes the status of its synthesizers outside its passes.
func TestASynthesizerWhoseStatusFailsForAnHourIsLoggedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		log := &apiservertest.Log{}
		j.w.report = linesTo(log)
		j.start(t)
		j.w.api.mu.Lock()
		j.w.api.refuseStatus = 1 << 30
		j.w.api.mu.Unlock()
		j.edit("system", 2, 0, 3, 0, 4)
		time.Sleep(time.Hour - time.Minute)
		if lines := failures(log); len(lines) != 1 {
			t.Errorf("logged %d failures in an hour, want one: %q", len(lines), lines[:min(3, len(lines))])
		}
		j.w.api.mu.Lock()
		j.w.api.refuseStatus = 0
		j.w.api.mu.Unlock()
		time.Sleep(2 * time.Minute)
		if lines := log.Lines(); !strings.HasPrefix(lines[len(lines)-1], "following the Synthesizers works again, ") {
			t.Errorf("the last line is %q, want one that says what works again", lines[len(lines)-1])
		}
	})
}

// Nobody tries the write again.
func TestTheFailureOfASynthesizerEndsWithIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := rackWorld(t, 1)
		log := &apiservertest.Log{}
		j.w.report = linesTo(log)
		j.start(t)
		j.w.api.mu.Lock()
		j.w.api.refuseStatus = 1 << 30
		j.w.api.mu.Unlock()
		j.edit("system", 2, 0, 3, 0, 4)
		time.Sleep(5 * time.Minute)
		j.w.api.remove(synthesizersPath, rack)
		time.Sleep(2 * time.Minute)
		if lines := log.Lines(); !strings.HasPrefix(lines[len(lines)-1], "following the Synthesizers works again, 5m") {
			t.Errorf("the last line is %q, want one that the failure is over", lines[len(lines)-1])
		}
	})
}
