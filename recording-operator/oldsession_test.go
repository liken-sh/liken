package main

import (
	"testing"
	"time"
)

// Nobody knows yet which inputs of an old session have sound, so no Song could
// have its layers.
func TestAnEditOfAnOldSessionWaitsForItsInputs(t *testing.T) {
	sounds := map[string]map[string]soundSpan{"session-uid": {"guitar": {96000, 960000}, "bass": {96000, 960000}}}
	cases := []struct {
		name string
		do   func(e *evening)
		// song is the Song that the API server has in the end, and fact and message
		// what the page said before that.
		song, fact, message string
	}{
		{"the inputs come after a while", func(e *evening) {
			e.wait(time.Minute)
			e.f.sounds = sounds
		}, "stopped at 0.0 | guitar *1:0.0–18.0 | >bass *1:0.0–18.0", "Not saved yet: looking for the inputs", ""},
		{"nobody can tell", func(e *evening) {
			e.f.noSounds = "Couldn't tell which inputs have sound: it isn't in the archive"
			e.wait(time.Minute)
		}, "", "Not saved", "Couldn't tell which inputs have sound: it isn't in the archive"},
		{"somebody closes the song", func(e *evening) {
			e.key("esc")
			e.f.sounds = sounds
			e.wait(time.Minute)
		}, "", "Not saved yet: looking for the inputs", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := oldSessionChosen(t)
			e.key("enter", "=")
			if c.message != "" {
				e.f.noSounds = c.message
			}
			page, message := e.p.draw(e.f)
			if page.Header.Fact != c.fact || message != c.message {
				t.Errorf("the page says %q and %q, want %q and %q", page.Header.Fact, message, c.fact, c.message)
			}
			c.do(e)
			e.wait(time.Second)
			if len(e.writes) > 1 || (len(e.writes) == 0) != (c.song == "") {
				t.Fatalf("there are %d writes, want one for a Song with layers, and none otherwise", len(e.writes))
			}
			if c.song == "" {
				return
			}
			song := e.song()
			if got := e.log(); got != c.song || len(song.Spec.Layers) != 2 || song.Spec.Click == nil {
				t.Errorf("the song is\n%s\nwant\n%s\nwith its click: %+v", got, c.song, song.Spec)
			}
		})
	}
}
