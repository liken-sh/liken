package main

// The one claim for a Sink that the tuner shares with the splitter, the player, and the conductor.

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/studio-operator/studio"
)

// Another interface of the Studio is away, and the Sink gets another selector. With two claims, the
// splitter would wait for the tuner.
func TestAnotherSinkWhileAnInterfaceIsAway(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.playAlong(t, tuning)
		w.addPhone(mixerOff)
		w.wait(5 * second)
		w.addPhone(mixerOff, func(s *studio.Studio) { s.Status.Playback[0].Selector = "true" })
		w.wait(time.Minute)
		var claims []string
		for _, each := range w.claimsFor(t, componentSplitter) {
			claims = append(claims, each.Name)
		}
		if len(claims) != 1 {
			t.Fatalf("the claims are %q, want one", claims)
		}
		for _, key := range []string{splitterKey, tunerKeyInTest} {
			if used := claimNames(stored[deployment](t, w.api, deploymentsKind, key).Spec.Template.Spec); !slices.Equal(used, claims) {
				t.Errorf("%s uses the claims %q, want %q", key, used, claims)
			}
		}
	})
}

// playingRoom is a Recorder whose programs come and go in a random order, and a mixer that does too.
type playingRoom struct {
	*world
	keys  map[string]string
	saved map[string]any
	did   []string
}

func newPlayingRoom(t *testing.T) *playingRoom {
	w := newWorld(t)
	w.applyMuteAccess(t)
	w.clockRoom(t, tuning, layering, playingAlong, findingChords("vocal"))
	w.wait(2 * second)
	keys := map[string]string{"tuner": tunerKeyInTest, "chords": chordsKeyInTest, "layers": playerKey, "playAlong": splitterKey, "clock": conductorKey}
	return &playingRoom{world: w, keys: keys, saved: clone(w.recorder(t))["spec"].(object)}
}

func (r *playingRoom) moveMixer(chance *rand.Rand) {
	noPlayback := playsNothing("NoSink", "The Mixer has no Sink", noSink)
	moves := []struct {
		name string
		act  func()
	}{
		{"all on", func() { r.addPhone() }},
		{"the mixer off", func() {
			r.api.put(sourcesKind, readySource())
			r.api.put(studiosKind, practiceRoom(withPhone, mixerOff, noPlayback))
		}},
		{"no Sink", func() { r.addPhone(noPlayback) }},
		{"no node of the Source", func() { r.api.put(sourcesKind, readySource()) }},
		{"another interface off", func() { r.addPhone(mixerOff) }},
		{"another selector with it", func() {
			r.addPhone(mixerOff, func(s *studio.Studio) { s.Status.Playback[0].Selector = "true" })
		}},
	}
	move := moves[chance.IntN(len(moves))]
	move.act()
	r.did = append(r.did, move.name)
}

func (r *playingRoom) toggle(chance *rand.Rand) {
	name := []string{"tuner", "layers", "playAlong", "clock", "chords"}[chance.IntN(5)]
	r.setRecorder(func(spec object) {
		if _, on := spec[name]; on {
			delete(spec, name)
		} else {
			spec[name] = r.saved[name]
		}
	})
	r.did = append(r.did, name)
}

// expectOneClaim fails unless every program uses the one claim that is there, and there is none
// without a program.
func (r *playingRoom) expectOneClaim(t *testing.T) {
	t.Helper()
	did := strings.Join(r.did, ", ")
	claims, programs := r.claimsFor(t, componentSplitter), 0
	for name, key := range r.keys {
		if !r.api.exists(deploymentsKind, key) {
			continue
		}
		programs++
		used := claimNames(stored[deployment](t, r.api, deploymentsKind, key).Spec.Template.Spec)
		if len(claims) != 1 || !slices.Contains(used, claims[0].Name) {
			t.Errorf("after %s: %s uses the claims %q, and there are %d", did, name, used, len(claims))
		}
	}
	if len(claims) != min(programs, 1) {
		t.Errorf("after %s: %d claims for %d programs", did, len(claims), programs)
	}
}

func TestTheProgramsOfAMixerShareOneClaim(t *testing.T) {
	t.Parallel()
	for seed := range uint64(8) {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				chance, r := rand.New(rand.NewPCG(seed, 0)), newPlayingRoom(t)
				for range 8 {
					if chance.IntN(3) == 0 {
						r.moveMixer(chance)
					} else {
						r.toggle(chance)
					}
					r.wait(3 * second)
					r.expectOneClaim(t)
				}
			})
		})
	}
}
