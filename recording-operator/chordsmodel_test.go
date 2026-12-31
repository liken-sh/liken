package main

import (
	"os"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// The tests of the program read the same examples.
func TestTheOperatorReadsWhatTheFinderSaysAboutItsModel(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile("recorder/testdata/chords-model.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	want := []chordsModel{{Name: "small-1"}, {Name: "own-1", Failure: "chords.safetensors: conv1a.bias is missing"}}
	for index, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		if got, err := readChordsModel([]byte(line)); err != nil || got != want[index] {
			t.Errorf("the line %s is %+v (%v), want %+v", line, got, err, want[index])
		}
	}
}

func TestAChordFinderThatDoesNotAnswerAboutItsModel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.cluster.tuners.blocked.Store(true)
		w.findChords(t, findingChords("phone"), usingModel(chordsModelImage))
		w.wait(2 * unreachableAfter)
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, "has access", "can't ask it about the model of "+chordsModelImage, "refused")
		w.cluster.tuners.blocked.Store(false)
		w.wait(2 * maxReconnect)
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, "uses the model made-up")
	})
}
