package main

import (
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

func TestAForgottenSongEnds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
		want int
	}{
		{"nobody is there", func(e *evening) { e.wait(31 * time.Minute) }, 1},
		{"not yet", func(e *evening) { e.wait(29 * time.Minute) }, 0},
		{"a key", func(e *evening) {
			e.wait(20 * time.Minute)
			e.key("up")
			e.wait(20 * time.Minute)
		}, 0},
		{"a sound", func(e *evening) {
			e.wait(20 * time.Minute)
			e.loud["vocal"] = -45
			e.wait(time.Second)
			delete(e.loud, "vocal")
			e.wait(20 * time.Minute)
		}, 0},
		{"a quieter sound", func(e *evening) {
			e.loud["vocal"] = -46
			e.wait(31 * time.Minute)
		}, 1},
		{"the drums of a Sequencer", func(e *evening) {
			e.f.clock.bySequencers = []string{"overhead-left", "overhead-right"}
			e.loud["overhead-left"], e.loud["overhead-right"] = -12, -12
			e.wait(31 * time.Minute)
		}, 1},
		{"nobody knows whether it's the drums", func(e *evening) {
			e.loud["overhead-left"], e.loud["overhead-right"] = -12, -12
			e.wait(41 * time.Minute)
		}, 0},
		{"somebody plays to the drums of a Sequencer", func(e *evening) {
			e.f.clock.bySequencers = []string{"overhead-left", "overhead-right"}
			e.loud["overhead-left"], e.loud["overhead-right"] = -12, -12
			e.wait(20 * time.Minute)
			e.f.clock.bySequencers = nil
			e.wait(time.Second)
			e.f.clock.bySequencers = []string{"overhead-left", "overhead-right"}
			e.wait(20 * time.Minute)
		}, 0},
		{"a long take", func(e *evening) {
			e.key("space")
			e.until(0)
			e.loud["vocal"] = -50
			e.wait(40 * time.Minute)
		}, 0},
		{"nobody knows the levels", func(e *evening) {
			e.f.inputs = nil
			e.wait(2 * time.Hour)
		}, 0},
		{"a session without a song", func(e *evening) {
			e.key("esc", "esc")
			e.did = nil
			e.f.room = savedRoom{state: stateRecording, shown: &recording.Recording{}}
			e.wait(2 * time.Hour)
		}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := guitarThen(t)
			c.do(e)
			if got := effectsOf[stopRecording](e); len(got) != c.want {
				t.Errorf("ended %+v, want %d", got, c.want)
			}
		})
	}
}
