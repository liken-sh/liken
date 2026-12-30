package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// waveScreen is a screen that asks control for waves, with a player behind it.
type waveScreen struct {
	*fakePlayer
	control *apiservertest.Server
	waves   *waves
}

func newWaveScreen(t *testing.T) *waveScreen {
	t.Helper()
	s := &waveScreen{fakePlayer: startFakePlayer(t)}
	s.waves = newWaves(s.fakePlayer)
	server := newScreenServer(&overview{})
	server.waves = s.waves
	s.control = apiservertest.Start(t, server)
	song := aSong(4, "l1")
	s.song = &song
	s.waves.show(fakePlayerAddress, map[string]string{"l1-4": "l1", "l9-4": "l9"})
	return s
}

func (s *waveScreen) ask(ctx context.Context, t *testing.T, query string) *http.Response {
	t.Helper()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://screen/waves?"+query, nil)
	response, err := s.control.RoundTrip(request)
	if err != nil {
		t.Fatalf("GET /waves: %v", err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	return response
}

// The lines are the player's own, and the player gets the name of the layer.
func TestAWavePassesThroughAsThePlayerSaysIt(t *testing.T) {
	t.Parallel()
	want := readTestdata(t, "play-waves.jsonl")
	synctest.Test(t, func(t *testing.T) {
		s := newWaveScreen(t)
		asked := ""
		s.fakePlayer.waves = func(w http.ResponseWriter, r *http.Request) {
			asked = r.URL.RawQuery
			_, _ = io.WriteString(w, want)
		}
		response := s.ask(t.Context(), t, "wave=l1-4&from=-4800&step=1500&count=1920&else=1")
		body, err := io.ReadAll(response.Body)
		if err != nil || string(body) != want {
			t.Errorf("the screen got %q and %v, want %q", body, err, want)
		}
		if asked != "count=1920&from=-4800&layer=l1&step=1500" {
			t.Errorf("the player got %q", asked)
		}
	})
}

func TestALineOfAWaveArrivesAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newWaveScreen(t)
		s.fakePlayer.waves = func(w http.ResponseWriter, _ *http.Request) {
			for line := range 3 {
				time.Sleep(min(time.Duration(line), 1) * 10 * second)
				_, _ = fmt.Fprintln(w, line)
				w.(http.Flusher).Flush()
			}
		}
		began := time.Now()
		lines := bufio.NewScanner(s.ask(t.Context(), t, "wave=l1-4").Body)
		for line := range 3 {
			lines.Scan()
			if got := time.Since(began); lines.Text() != fmt.Sprint(line) || got != time.Duration(line)*10*second {
				t.Errorf("the line %q came after %s", lines.Text(), got)
			}
		}
	})
}

func TestTheStatusOfAWave(t *testing.T) {
	t.Parallel()
	refuse := func(status int) func(*waveScreen) {
		return func(s *waveScreen) {
			s.fakePlayer.waves = func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", status) }
		}
	}
	cases := []struct {
		name, query string
		before      func(*waveScreen)
		want        int
	}{
		{"a wave", "wave=l1-4&from=0&step=480&count=250", func(*waveScreen) {}, 200},
		{"a name from before", "wave=l1-3&from=0&step=480&count=250", func(*waveScreen) {}, 404},
		{"no name", "layer=l1&from=0&step=480&count=250", func(*waveScreen) {}, 404},
		{"a layer that the player hasn't loaded yet", "wave=l9-4&from=0&step=480&count=250", func(*waveScreen) {}, 503},
		{"a step that is too short", "wave=l1-4&from=0&step=479&count=250", func(*waveScreen) {}, 400},
		{"too many readers", "wave=l1-4", refuse(503), 503},
		{"a fault of the player", "wave=l1-4", refuse(500), 503},
		{"no player", "wave=l1-4", func(s *waveScreen) { s.waves.show("", map[string]string{"l1-4": "l1"}) }, 503},
		{"a player that is gone", "wave=l1-4", func(s *waveScreen) { s.kill() }, 503},
		{"no song", "wave=l1-4", func(s *waveScreen) { s.waves.show("", nil) }, 404},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newWaveScreen(t)
				c.before(s)
				if got := s.ask(t.Context(), t, c.query).StatusCode; got != c.want {
					t.Errorf("the status is %d, want %d", got, c.want)
				}
			})
		})
	}
}

// stalls answers with one line, and then with nothing until control leaves.
func (s *waveScreen) stalls() (open func() int) {
	readers := make(chan struct{}, 16)
	s.fakePlayer.waves = func(w http.ResponseWriter, r *http.Request) {
		readers <- struct{}{}
		_, _ = fmt.Fprint(w, "{}\n{\"la")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		<-readers
	}
	return func() int { return len(readers) }
}

func TestAFewWavesAtTheSameTimeUntilTheScreenLeaves(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newWaveScreen(t)
		open := s.stalls()
		ctx, leave := context.WithCancel(t.Context())
		var statuses []int
		for range wavesAtOnce + 1 {
			response := s.ask(ctx, t, "wave=l1-4")
			statuses = append(statuses, response.StatusCode)
			_, _ = bufio.NewReader(response.Body).ReadString('\n')
		}
		if want := []int{200, 200, 200, 200, 503}; !slices.Equal(statuses, want) || open() != wavesAtOnce {
			t.Errorf("the statuses are %v with %d readers at the player, want %v", statuses, open(), want)
		}
		leave()
		synctest.Wait()
		if open() != 0 {
			t.Errorf("the player still reads for %d screens that left", open())
		}
		if got := s.ask(t.Context(), t, "wave=l1-4").StatusCode; got != 200 {
			t.Errorf("the next wave has the status %d", got)
		}
	})
}

func TestTheScreenKnowsThatAWaveWasCut(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(*waveScreen)
	}{
		{"the player is gone", func(s *waveScreen) { s.cut() }},
		{"the player hangs", func(*waveScreen) {}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newWaveScreen(t)
				s.stalls()
				response := s.ask(t.Context(), t, "wave=l1-4")
				time.AfterFunc(second, func() { c.act(s) })
				body, err := io.ReadAll(response.Body)
				if err == nil || string(body) != "{}\n" {
					t.Errorf("the screen got %q and the error %v, want the whole lines and an error", body, err)
				}
			})
		})
	}
}

func TestWithoutLayersThereAreNoWaves(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newWaveScreen(t)
		plain := apiservertest.Start(t, newScreenServer(&overview{}))
		s.control = plain
		if got := s.ask(t.Context(), t, "wave=l1-4").StatusCode; got != 404 {
			t.Errorf("the status is %d, want 404", got)
		}
	})
}
