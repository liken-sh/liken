package main

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// listening is control's side of a player: the feed and what it said.
type listening struct {
	*fakePlayer
	feed *playerFeed
	logs []string
	// answers has every answer, as "take r2 accepted".
	answers []string
}

const loadedSong = "9d3c1f7e-0a44-4c7e-8a51-2b1f6f0f1d20"

// aSong is a song of 10 seconds with one layer for each name.
func aSong(generation int64, layers ...string) playerLoad {
	song := playerLoad{Song: loadedSong, Generation: generation, SampleRate: 48000, Recordings: []playerRecording{{UID: "5b0e", SampleRate: 48000, Frames: 4800000}}, Layers: []playerLayer{}}
	for _, layer := range layers {
		song.Layers = append(song.Layers, playerLayer{ID: layer, Pieces: []playerPiece{{Recording: "5b0e", Tracks: []playerTrack{{"guitar", 1, 1}}, Frames: 480000}}})
	}
	return song
}

func aMix(tempo float64) playerMix {
	return playerMix{Layers: map[string]float64{"l1": 1}, Click: &playerClick{BeatsPerMinute: tempo, Beats: 4, Unit: 4}}
}

func listenFrom(run string, from int64) playerCommand {
	return playerCommand{Do: playListen, Run: run, From: &from, BeatOne: new(int64(0))}
}

func jumpTo(run string, from int64) playerCommand {
	return playerCommand{Do: playJump, Run: run, From: &from, BeatOne: new(int64(0))}
}

func takeAt(run string, from, at int64) playerCommand {
	return playerCommand{Do: playTake, Run: run, From: &from, At: &at, BeatOne: &at}
}

func stopOf(run string) playerCommand { return playerCommand{Do: playStop, Run: run} }

// newListening connects to a player that has nothing.
func newListening(t *testing.T) *listening {
	t.Helper()
	l := &listening{fakePlayer: startFakePlayer(t)}
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	var logging sync.Mutex
	l.feed = newPlayerFeed(ctx, &running, l.fakePlayer, func() {}, func(line string) {
		logging.Lock()
		defer logging.Unlock()
		l.logs = append(l.logs, line)
	})
	t.Cleanup(func() {
		cancel()
		running.Wait()
	})
	l.feed.connect(fakePlayerAddress)
	synctest.Wait()
	return l
}

// newLoaded has a song and a mix too.
func newLoaded(t *testing.T) *listening {
	t.Helper()
	l := newListening(t)
	l.feed.load(aSong(1, "l1"))
	synctest.Wait()
	l.feed.mixes(aMix(96))
	wait(second)
	return l
}

func (l *listening) hear(t *testing.T) playerHearing {
	t.Helper()
	heard := l.feed.take()
	for _, each := range heard.answers {
		l.answers = append(l.answers, fmt.Sprintf("%s %s %s", each.command.Do, each.command.Run, each.outcome))
	}
	if heard.state == nil {
		t.Fatal("control has no state of the player")
	}
	return heard
}

func (l *listening) expectState(t *testing.T, want string) playerState {
	t.Helper()
	got := *l.hear(t).state
	if got.State != want {
		t.Fatalf("the player is %s, want %s", got.State, want)
	}
	return got
}

func (l *listening) expectAnswers(t *testing.T, want ...string) {
	t.Helper()
	l.hear(t)
	if !slices.Equal(l.answers, want) {
		t.Errorf("the answers are %q, want %q", l.answers, want)
	}
}

// sent has the requests as "take r2", and "load", "mix", and "unload".
func (l *listening) sent() []string {
	var list []string
	for _, request := range l.puts("") {
		name := strings.TrimPrefix(request.path, "/")
		if name == "play" {
			var command playerCommand
			_ = json.Unmarshal([]byte(request.body), &command)
			name = command.Do + " " + command.Run
		}
		if name == "load" && request.body == "" {
			name = "unload"
		}
		list = append(list, name)
	}
	return list
}

func (l *listening) expectSent(t *testing.T, want ...string) {
	t.Helper()
	if got := l.sent(); !slices.Equal(got, want) {
		t.Errorf("the player got %q, want %q", got, want)
	}
}

func TestATakeRunsFromItsCountInToItsStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.expectState(t, playerReady)
		l.feed.play(takeAt("r1", -120000, 0))
		synctest.Wait()
		l.expectState(t, playerCountIn)
		wait(2500 * time.Millisecond)
		l.expectState(t, playerTaking)
		wait(second)
		l.feed.play(stopOf("r1"))
		synctest.Wait()
		got := l.expectState(t, playerStopped)
		if *got.At != 48000 || len(got.Anchors) != 1 || got.Anchors[0].At != -120000 {
			t.Errorf("the run ended at %d with the anchors %v", *got.At, got.Anchors)
		}
		l.expectAnswers(t, "take r1 accepted", "stop r1 accepted")
	})
}

// The song and the mix are there before the first note, so the count-in has its
// click and the layer that somebody plays again is silent.
func TestATakeWaitsForTheSongAndTheMixOfItsKey(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newListening(t)
		l.slow["/load"], l.slow["/mix"] = 300*time.Millisecond, 500*time.Millisecond
		l.feed.load(aSong(1, "l1"))
		l.feed.mixes(aMix(96))
		l.feed.play(takeAt("r1", -120000, 0))
		wait(499 * time.Millisecond)
		if got := l.puts("/play"); len(got) != 0 {
			t.Fatalf("the take went out before the mix was there: %v", got)
		}
		wait(time.Millisecond)
		l.expectState(t, playerCountIn)
	})
}

func TestASlowSongHoldsBackNoStopAndNoMute(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.feed.play(listenFrom("r1", 0))
		wait(second)
		l.change(func() { l.slow["/load"] = 4 * time.Second })
		l.feed.load(aSong(2, "l1", "l2"))
		wait(10 * time.Millisecond)
		pressed := time.Now()
		l.feed.mixes(aMix(100))
		l.feed.play(stopOf("r1"))
		synctest.Wait()
		l.expectState(t, playerStopped)
		for _, path := range []string{"/mix", "/play"} {
			all := l.puts(path)
			if last := all[len(all)-1]; last.at != pressed {
				t.Errorf("PUT %s arrived %s after the key", path, last.at.Sub(pressed))
			}
		}
	})
}

func TestAStopBeforeTheTakeWentOutLeavesNothingToStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newListening(t)
		l.slow["/load"] = second
		l.feed.load(aSong(1, "l1"))
		l.feed.play(takeAt("r1", -120000, 0))
		wait(100 * time.Millisecond)
		l.feed.play(stopOf("r1"))
		wait(10 * second)
		l.expectSent(t, "load")
		l.expectState(t, playerReady)
		l.expectAnswers(t, "take r1 withdrawn", "stop r1 accepted")
	})
}

func TestAStopThatOvertakesItsTakeEndsItAllTheSame(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.change(func() { l.slow["/play"] = 200 * time.Millisecond })
		l.feed.play(takeAt("r1", -120000, 0))
		synctest.Wait()
		l.change(func() { l.slow["/play"] = 0 })
		l.feed.play(stopOf("r1"))
		wait(second)
		l.expectState(t, playerStopped)
		l.expectSent(t, "load", "mix", "take r1", "stop r1", "stop r1")
	})
}

func TestTwoQuickStopsAndTheNextTake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.feed.play(takeAt("r1", -120000, 0))
		wait(5 * second)
		l.change(func() { l.slow["/play"] = 100 * time.Millisecond })
		l.feed.play(stopOf("r1"))
		l.feed.play(stopOf("r1"))
		l.feed.play(listenFrom("r2", 0))
		wait(second)
		l.expectState(t, playerListening)
		l.expectAnswers(t, "take r1 accepted", "stop r1 accepted", "stop r1 accepted", "listen r2 accepted")
	})
}

func TestOnlyTheNewestMixAndTheNewestJumpGoOut(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.feed.play(listenFrom("r1", 0))
		wait(100 * time.Millisecond)
		l.change(func() { l.slow["/mix"], l.slow["/play"] = 100*time.Millisecond, 100*time.Millisecond })
		for step := range 10 {
			l.feed.mixes(aMix(float64(100 + step)))
			l.feed.play(jumpTo("r1", int64(step)*1000))
			wait(time.Millisecond)
		}
		wait(second)
		if mixes, commands := len(l.puts("/mix")), len(l.puts("/play")); mixes != 3 || commands != 3 {
			t.Errorf("the player got %d mixes and %d commands, want 3 of each", mixes, commands)
		}
		if l.mix.Click.BeatsPerMinute != 109 || l.from != 9000 {
			t.Errorf("the player has the tempo %v and is at %d, want 109 and 9000", l.mix.Click.BeatsPerMinute, l.from)
		}
	})
}

func TestTheSameMixGoesOutOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.feed.mixes(aMix(96))
		l.feed.load(aSong(1, "l1"))
		wait(second)
		l.expectSent(t, "load", "mix")
	})
}

func TestWhatThePlayerSaysAboutACommand(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		before  func(*listening)
		command playerCommand
		want    playerOutcome
		message string
	}{
		{"nothing is wrong", func(*listening) {}, listenFrom("r1", 0), playerAccepted, ""},
		{"400", func(*listening) {}, playerCommand{Do: "rewind", Run: "r1"}, playerRefused, "the body isn't a command"},
		{"409", func(l *listening) { l.feed.play(takeAt("r0", 0, 0)) }, listenFrom("r1", 0), playerNotNow, "a take runs"},
		{"503", func(l *listening) { l.failsBecause("The Sink is gone") }, listenFrom("r1", 0), playerNoSink, "The Sink is gone"},
		{"another status", func(l *listening) { l.change(func() { l.refuses["/play"] = 500 }) }, listenFrom("r1", 0), playerRefused, "the test refuses it"},
		{"no answer", func(l *listening) { l.change(func() { l.slow["/play"] = time.Hour }) }, listenFrom("r1", 0), playerGone, ""},
		{"a lost answer", func(l *listening) { l.change(func() { l.hangs["/play"] = true }) }, listenFrom("r1", 0), playerAccepted, ""},
		{"no program", func(l *listening) { l.kill() }, listenFrom("r1", 0), playerGone, ""},
		{"a stop without a program", func(l *listening) { l.kill() }, stopOf("r1"), playerGone, ""},
		{"a song that is refused", func(l *listening) {
			l.change(func() { l.refuses["/load"] = 400 })
			l.feed.load(aSong(2, "l1"))
		}, listenFrom("r1", 0), playerRefused, "the test refuses it"},
		{"a song that takes too long", func(l *listening) {
			l.change(func() { l.slow["/load"] = 4 * second })
			l.feed.load(aSong(2, "l1"))
		}, listenFrom("r1", 0), playerSlow, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLoaded(t)
				c.before(l)
				synctest.Wait()
				l.hear(t)
				l.feed.play(c.command)
				wait(commandLimit)
				want := []playerAnswer{{c.command, c.want, c.message}}
				if got := l.feed.take().answers; !reflect.DeepEqual(got, want) {
					t.Errorf("the answers are %+v, want %+v", got, want)
				}
			})
		})
	}
}

func TestARefusedSongIsAProblemUntilTheNextOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		wrong := aSong(2, "l1")
		wrong.Recordings = []playerRecording{}
		l.feed.load(wrong)
		wait(10 * second)
		const want = `a piece of the layer "l1" names the recording "5b0e", which isn't in recordings`
		if got := l.hear(t).problem; got != want {
			t.Errorf("the problem is %q, want %q", got, want)
		}
		l.expectSent(t, "load", "mix", "load")
		l.feed.load(aSong(3, "l1"))
		synctest.Wait()
		if got := l.hear(t).problem; got != "" {
			t.Errorf("the problem is %q after a song that is right", got)
		}
	})
}

func TestAFailedSongIsSentAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newListening(t)
		l.refuses["/load"] = 500
		l.feed.load(aSong(1, "l1"))
		wait(2500 * time.Millisecond)
		l.change(func() { l.refuses["/load"] = 0 })
		wait(second)
		l.expectState(t, playerReady)
		l.expectSent(t, "load", "load", "load", "load")
		if len(l.logs) != 1 {
			t.Errorf("control logged %q, want one line", l.logs)
		}
	})
}

func TestASongThatSomebodyLeftIsUnloaded(t *testing.T) {
	t.Parallel()
	unload := func(l *listening) { l.feed.unload() }
	cases := []struct {
		name  string
		steps []func(*listening)
		want  []string
	}{
		{"once", []func(*listening){unload}, []string{"load", "mix", "unload"}},
		{"and again for the next connection", []func(*listening){unload, func(l *listening) { l.cut() }}, []string{"load", "mix", "unload", "unload"}},
		{"while the player was gone", []func(*listening){func(l *listening) { l.kill() }, unload, func(l *listening) { l.revive() }}, []string{"load", "mix", "unload"}},
		{"another song", []func(*listening){unload, func(l *listening) { l.feed.load(aSong(2, "l1")) }}, []string{"load", "mix", "unload", "load"}},
		{"by the control before this one", []func(*listening){func(l *listening) {
			l.feed.connect("")
			next := newPlayerFeed(l.feed.ctx, l.feed.running, l.feed.transport, func() {}, func(string) {})
			next.connect(fakePlayerAddress)
		}}, []string{"load", "mix", "unload"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLoaded(t)
				for _, step := range c.steps {
					step(l)
					wait(3 * second)
				}
				l.expectSent(t, c.want...)
			})
		})
	}
}

func TestAfterTheConnectionTheSongAndTheMixGoOutAgainAndNoCommand(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.feed.play(listenFrom("r1", 0))
		wait(second)
		l.cut()
		wait(second)
		l.expectState(t, playerListening)
		got := l.sent()
		slices.Sort(got[3:])
		if want := []string{"load", "mix", "listen r1", "load", "mix"}; !slices.Equal(got, want) {
			t.Errorf("the player got %q, want %q", got, want)
		}
	})
}

// The place of the take comes from this line.
func TestThePlayerDiesInTheMiddleOfATake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.feed.play(takeAt("r1", -120000, 0))
		wait(5 * second)
		l.kill()
		synctest.Wait()
		heard := l.hear(t)
		if heard.connected || heard.state.State != playerTaking || time.Since(heard.heardAt) > 50*time.Millisecond || *heard.state.At < 117600 || len(heard.state.Anchors) != 1 {
			t.Errorf("after the end of the player, control has %+v", heard)
		}
		l.revive()
		wait(3 * second)
		l.expectState(t, playerReady)
	})
}

// A take that starts when a player comes back would surprise people.
func TestACommandDoesNotOutliveItsPlayer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newListening(t)
		l.slow["/load"] = second
		l.feed.load(aSong(1, "l1"))
		l.feed.play(takeAt("r1", -120000, 0))
		wait(100 * time.Millisecond)
		l.kill()
		synctest.Wait()
		l.revive()
		wait(10 * second)
		l.expectState(t, playerReady)
		l.expectSent(t, "load", "load")
		l.expectAnswers(t, "take r1 gone")
	})
}

func TestThePlayerMovesToAnotherAddress(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.feed.play(listenFrom("r1", 0))
		wait(second)
		l.feed.connect("")
		synctest.Wait()
		if heard := l.hear(t); heard.connected || heard.state.Run != "r1" {
			t.Errorf("without an address, control has %+v", heard)
		}
		l.feed.play(stopOf("r1"))
		l.feed.connect("music.practice-player-2:8080")
		l.feed.connect("music.practice-player-2:8080")
		wait(second)
		if !l.hear(t).connected {
			t.Error("control isn't connected to the new address")
		}
		l.expectAnswers(t, "listen r1 accepted", "stop r1 gone")
		if got := len(l.puts("/load")); got != 2 {
			t.Errorf("the song went out %d times, want 2", got)
		}
	})
}

// The fake and the arithmetic of the places agree, so a test of a whole take can
// use both.
func TestATakeIsInItsPlaceWithTheFakePlayer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		began := time.Now()
		l.feed.play(takeAt("r1", -120000, 0))
		wait(4 * second)
		l.drops(playerDropout{From: 72000, To: 73024, Cause: "underrun"})
		wait(second)
		anchors := l.expectState(t, playerTaking).Anchors
		files := l.clockOf(960000, began)
		// After the break, the song is behind by its length.
		for index, want := range []int64{0, -1024} {
			got, known := anchors[index].placeOf(960000+120000, files, 48000, 48000, 0)
			if !known || got != want {
				t.Errorf("the anchor %d puts beat 1 at %d, want %d", index, got, want)
			}
		}
	})
}

func TestTheFakePlayerEndsASongAndFollowsAJump(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLoaded(t)
		l.feed.play(listenFrom("r1", 0))
		wait(second)
		l.feed.play(jumpTo("r1", 432000))
		wait(900 * time.Millisecond)
		if got := l.expectState(t, playerListening); len(got.Anchors) != 2 || got.Anchors[1].At != 432000 {
			t.Errorf("the anchors are %v", got.Anchors)
		}
		wait(100 * time.Millisecond)
		if got := l.expectState(t, playerStopped); *got.At != 480000 {
			t.Errorf("the run ended at %d, want 480000", *got.At)
		}
		l.failsBecause("The Sink is gone")
		synctest.Wait()
		l.expectState(t, playerFailed)
	})
}

// Every example of the player's state reaches the loop of control.
func TestTheExamplesOfThePlayersState(t *testing.T) {
	t.Parallel()
	for _, state := range []string{playerIdle, playerLoading, playerReady, playerListening, playerCountIn, playerLeadIn, playerTaking, playerStopped, playerFailed} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newListening(t)
				l.says(state)
				synctest.Wait()
				if got := l.expectState(t, state); got.Now == 0 {
					t.Errorf("the state is %+v", got)
				}
			})
		})
	}
}
