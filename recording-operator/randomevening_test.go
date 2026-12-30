package main

import (
	"cmp"
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// randomEvening is somebody who presses any key at any time, while they play,
// while the API server fails now and then, and while kubectl deletes layers.
type randomEvening struct {
	*evening
	random  *rand.Rand
	pressed []string
}

func (e *randomEvening) sometimes(oneIn int) bool { return e.random.Intn(oneIn) == 0 }

// next presses a key, and lets some time go by.
func (e *randomEvening) next() {
	keys := []string{
		"space", "space", "space", "delete", "delete", "n", "enter", "esc", "backspace", "x", "t", "i", "f", "shift+f", "up", "down", "left", "right",
		"shift+right", "home", "m", "s", "c", "1", "2", "3", "/", "=", "b", "g", "k", "r",
	}
	key := keys[e.random.Intn(len(keys))]
	if e.p.song == nil && e.p.field == nil {
		key = "enter"
	}
	for _, input := range []string{"guitar", "bass", "vocal"} {
		delete(e.loud, input)
		if e.sometimes(3) {
			e.loud[input] = -20
		}
	}
	e.refusing = e.sometimes(8)
	e.pressed = append(e.pressed, key)
	e.key(key)
}

func (e *randomEvening) goOn() {
	e.wait(time.Duration(1+e.random.Intn(80)) * 50 * time.Millisecond)
	if e.sometimes(25) {
		layers := e.f.songs[0].Spec.Layers
		e.kubectl(deleteLayer(layers[e.random.Intn(len(layers))].ID, e.sometimes(2)))
	}
}

// lostTake finds a take that the Song had before and doesn't have now, or that has
// no layer.
func lostTake(before, now recording.SongSpec) string {
	for _, take := range before.Takes {
		if !slices.ContainsFunc(now.Takes, func(t recording.Take) bool { return t.ID == take.ID }) {
			return "the take " + take.ID + " is lost"
		}
	}
	for _, take := range now.Takes {
		if !slices.ContainsFunc(now.Layers, func(l recording.Layer) bool { return l.ID == take.Layer }) {
			return "the take " + take.ID + " has no layer"
		}
	}
	return ""
}

func touchesTheRoom(e effect) bool {
	switch e.(type) {
	case startRecording, stopRecording, playerCommand:
		return true
	}
	return false
}

// wrongKey says what a key must never do.
func (e *randomEvening) wrongKey(field, running bool, did []effect) string {
	key := e.pressed[len(e.pressed)-1]
	switch {
	case field && slices.ContainsFunc(did, touchesTheRoom):
		return "a key in a field did something to the room"
	case key == "delete" && running && e.p.song.run == nil:
		return "delete ended a run"
	}
	return ""
}

// wrongPage says what the page must never have.
func (e *randomEvening) wrongPage() string {
	s := e.p.song
	switch {
	case s == nil:
	case e.p.field != nil && (s.run != nil || s.pending != nil):
		return "a field is open while something runs"
	case s.run == nil && s.pending == nil && s.lit != litClick && s.removed == nil && layerIn(s.heardSong(), s.lit) == nil:
		return "the selected layer isn't there"
	}
	return ""
}

func TestNoKeyLosesATake(t *testing.T) {
	for seed := range int64(16) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			e := &randomEvening{evening: opened(t, withChorus("guitar", "bass", "vocal")), random: rand.New(rand.NewSource(seed))}
			for range 120 {
				field, running, did := e.p.field != nil, e.p.song != nil && e.p.song.run != nil, len(e.did)
				before := e.f.songs[0].Spec
				e.next()
				wrong := e.wrongKey(field, running, e.did[did:])
				e.goOn()
				wrong = cmp.Or(wrong, e.wrongPage(), lostTake(before, e.f.songs[0].Spec))
				if wrong != "" || len(e.f.songs) != 1 {
					t.Fatalf("%s, and there are %d songs after %v", wrong, len(e.f.songs), e.pressed)
				}
			}
			e.p.draw(e.f)
		})
	}
}
