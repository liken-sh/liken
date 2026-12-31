package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Only the log says why a chord finder has no sound.
func TestWhyAChordFinderHearsNothing(t *testing.T) {
	t.Parallel()
	refuses := func(status int) func(*testing.T, *fakeAudio) {
		return func(_ *testing.T, f *fakeAudio) { f.refuse, f.told = status, problem{Detail: "not now"} }
	}
	for name, c := range map[string]struct {
		sound func(*testing.T, *fakeAudio)
		want  string
	}{
		"no authority":              {func(t *testing.T, f *fakeAudio) { f.remove(t, audioAuthorityFile) }, audioAuthorityFile},
		"no token":                  {func(t *testing.T, f *fakeAudio) { f.remove(t, audioTokenFile) }, audioTokenFile},
		"no access yet":             {refuses(http.StatusForbidden), "403 Forbidden: not now"},
		"an interface that is away": {refuses(http.StatusConflict), "409 Conflict: not now"},
		"a refusal without a word":  {func(_ *testing.T, f *fakeAudio) { f.refuse = http.StatusBadGateway }, "502 Bad Gateway"},
		"something else than sound": {func(_ *testing.T, f *fakeAudio) { f.garbled = true }, "listening: "},
		"too few channels":          {func(_ *testing.T, f *fakeAudio) { f.width = 4 }, "has 4 channels, and phone is number 11"},
		"silence":                   {func(_ *testing.T, f *fakeAudio) { f.silent = true }, "sent nothing for too long"},
		"no answer":                 {func(_ *testing.T, f *fakeAudio) { f.server.SetDown(true) }, "listening: "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newChordRoom(t)
				c.sound(t, r.audio)
				r.read(splitterAddress)
				wait(16 * second)
				r.mu.Lock()
				defer r.mu.Unlock()
				if len(r.logs) == 0 || !strings.Contains(strings.Join(r.logs, "\n"), c.want) {
					t.Errorf("the log is %q, want a line with %q", r.logs, c.want)
				}
			})
		})
	}
}

// audio-api itself waits up to 10 seconds for the machine of the interface.
func TestAChordFinderWaitsForASlowAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.audio.late = 9 * time.Second
		r.read(splitterAddress)
		wait(11 * second)
		if open, asked := r.audio.streams(); open != 1 || asked != 1 {
			t.Errorf("%d streams are open after %d requests, want the first one", open, asked)
		}
	})
}

// Each stream leaves an Event on the Source, and the kubelet replaces the token.
func TestAChordFinderAsksAgainWithPatience(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newChordRoom(t)
		r.audio.refuse = http.StatusForbidden
		r.read(splitterAddress)
		wait(20 * time.Minute)
		_, asked := r.audio.streams()
		if asked < 20 || asked > 30 {
			t.Errorf("%d requests in 20 minutes, want about one each minute", asked)
		}
		var waits []time.Duration
		for index, at := range r.audio.asked[1:4] {
			waits = append(waits, at.Sub(r.audio.asked[index]))
		}
		if want := []time.Duration{second, 2 * second, 4 * second}; !slices.Equal(waits, want) {
			t.Errorf("the first waits were %s, want %s", waits, want)
		}
		r.audio.write(t, audioTokenFile, "second")
		r.audio.change(func(f *fakeAudio) { f.refuse = 0 })
		wait(lastListenWait + second)
		if open, _ := r.audio.streams(); open != 1 {
			t.Errorf("%d streams are open, want one", open)
		}
		if got := r.audio.tokens; got[0] != "Bearer first" || got[len(got)-1] != "Bearer second" {
			t.Errorf("the tokens were %q, want the current one each time", got)
		}
	})
}
