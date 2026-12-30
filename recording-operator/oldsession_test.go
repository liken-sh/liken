package main

import (
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// Nobody knows yet which inputs of an old session have sound, so no Song could
// have its layers.
func TestAnEditOfAnOldSessionWaitsForItsInputs(t *testing.T) {
	t.Parallel()
	sounds := map[string]map[string]soundSpan{"session-uid": {"guitar": spanOf(96000, 960000), "bass": spanOf(96000, 960000)}}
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

// A Song without a layer would be a second entry beside the session.
func TestAnOldSessionInWhichNothingWasHeard(t *testing.T) {
	t.Parallel()
	const next = "Nothing was heard in this session. Its name is saved with your next take"
	record := func(e *evening) {
		e.key("space")
		e.until(0)
		e.plays(5*time.Second, "bass")
		e.key("space")
		e.wait(time.Second)
	}
	name := func(e *evening) {
		e.key("n")
		e.types("Harbor Lights")
		e.key("enter")
		e.wait(time.Second)
	}
	silent := func(e *evening) {
		e.f.sounds = map[string]map[string]soundSpan{"session-uid": {}}
		e.wait(time.Second)
	}
	cases := []struct {
		name          string
		do            func(e *evening)
		message, song string
	}{
		{"nobody changes anything", func(e *evening) { e.key("enter"); silent(e) }, "", ""},
		{"a name", func(e *evening) { name(e); silent(e) }, next, ""},
		{"a name, and the inputs are known already", func(e *evening) { silent(e); name(e) }, next, ""},
		{"the tempo", func(e *evening) { e.key("enter", "="); silent(e) }, "", ""},
		{"a name and a take", func(e *evening) { name(e); silent(e); record(e) }, "", "Harbor Lights"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := oldSessionChosen(t)
			c.do(e)
			page, message := e.p.draw(e.f)
			if message != c.message {
				t.Errorf("the page says %q, want %q", message, c.message)
			}
			if c.song == "" {
				if len(e.f.songs) != 0 || page.Header.Fact != "nothing was heard in this session" {
					t.Errorf("there are %d songs and the header says %q, want no Song and why", len(e.f.songs), page.Header.Fact)
				}
				return
			}
			if song := e.song(); song.Spec.Title != c.song || len(song.Spec.Layers) != 1 || page.Header.Fact != "Harbor Lights, 21 December" {
				t.Errorf("the song is %+v and the header says %q, want the name, one layer, and today", song.Spec, page.Header.Fact)
			}
		})
	}
}

// The song keeps the name of its session, also when none of its takes is from there.
func TestASessionThatBecameASongHasOneEntry(t *testing.T) {
	t.Parallel()
	all := []recording.Recording{session("guitar")}
	song := withChorus("guitar")
	song.Metadata.Name = all[0].Metadata.Name
	if got := openSessions(all, []recording.Song{song}); len(got) != 0 {
		t.Errorf("the list also has %v, want only the song", got)
	}
}
