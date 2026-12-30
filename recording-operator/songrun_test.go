package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// takeOf records a new layer: somebody plays the inputs from the place on for a
// time, and presses the space bar one second later.
func (e *evening) takeOf(d time.Duration, tracks ...string) {
	e.wait(time.Second)
	e.key("space")
	e.until(float64(e.p.song.place) / songRate)
	e.plays(d, tracks...)
	e.wait(time.Second)
	e.key("space")
	e.wait(time.Second)
}

// guitarThen is a room that is being saved, with a guitar of 20 seconds.
func guitarThen(t *testing.T) *evening {
	e := newSongOpened(t)
	e.takeOf(20*time.Second, "guitar")
	return e
}

// These are the traps of the demo's scripts.
func TestWhatBecomesOfATake(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"a first take", func(*evening) {}, "stopped at 0.0 | >guitar *1:0.0–20.1"},
		{"space twice at the end", func(e *evening) {
			e.key("space")
			e.until(1)
			e.plays(5*time.Second, "bass")
			e.key("space")
			e.wait(150 * time.Millisecond)
			e.key("space")
			e.wait(5 * time.Second)
		}, "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:0.0–6.0"},
		{"start over in a good take", func(e *evening) {
			e.key("backspace")
			e.until(1)
			e.plays(4*time.Second, "guitar")
			e.key("backspace")
			e.until(1)
			e.plays(3*time.Second, "guitar")
			e.key("space")
		}, "stopped at 0.0 | >guitar 1:0.0–20.1 2:0.0–5.0 *3:0.0–4.0"},
		{"start over in the first take of a layer", func(e *evening) {
			e.key("space")
			e.until(1)
			e.plays(4*time.Second, "bass")
			e.key("backspace")
			e.until(1)
			e.plays(3*time.Second, "bass")
			e.key("space")
		}, "stopped at 0.0 | guitar *1:0.0–20.1 | >bass 1:0.0–5.0 *2:0.0–4.0"},
		{"esc in a take", func(e *evening) {
			e.key("space")
			e.until(1)
			e.key("esc", "esc")
			e.plays(2*time.Second, "vocal")
			e.key("space")
		}, "stopped at 0.0 | guitar *1:0.0–20.1 | >vocal *1:0.0–3.0"},
		{"nobody plays", func(e *evening) {
			e.key("space")
			e.until(3)
			e.key("space")
		}, "stopped at 0.0 | >guitar *1:0.0–20.1 | nothing was heard, no take"},
		{"nobody plays in the count-in", func(e *evening) {
			e.key("space")
			e.until(-1)
			e.key("space")
		}, "stopped at 0.0 | >guitar *1:0.0–20.1"},
		{"somebody begins in the count-in", func(e *evening) {
			e.key("space")
			e.until(-1)
			e.plays(4*time.Second, "bass")
			e.key("space")
		}, "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:-1.1–3.0"},
		{"somebody plays only in the count-in", func(e *evening) {
			e.key("space")
			e.until(-1.5)
			e.plays(time.Second, "bass")
			e.wait(200 * time.Millisecond)
			e.key("space")
		}, "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:-1.6–-0.4"},
		{"a take from the middle", func(e *evening) {
			e.key("right", "right", "backspace")
			e.until(4.8)
			e.plays(3*time.Second, "guitar")
			e.wait(5 * time.Second)
			e.key("space")
		}, "stopped at 4.8 | >guitar 1:0.0–20.1 *2:4.8–7.9/1"},
		{"a pickup before a take from the middle", func(e *evening) {
			e.key("right", "right", "backspace")
			e.until(4.2)
			e.plays(3*time.Second, "guitar")
			e.key("space")
		}, "stopped at 4.8 | >guitar 1:0.0–20.1 *2:4.2–7.2/1"},
		{"somebody plays along to the count-in", func(e *evening) {
			e.key("right", "right", "backspace")
			e.until(2.5)
			e.plays(5*time.Second, "guitar")
			e.key("space")
		}, "stopped at 4.8 | >guitar 1:0.0–20.1 *2:4.8–7.5/1"},
		{"start over in a repair", func(e *evening) {
			e.key("right", "right", "backspace")
			e.until(4.8)
			e.plays(2*time.Second, "guitar")
			e.key("backspace")
			e.until(4.8)
			e.plays(time.Second, "guitar")
			e.key("space")
		}, "stopped at 4.8 | >guitar 1:0.0–20.1 2:4.8–6.8/1 *3:4.8–5.8/1"},
		{"a take after esc", func(e *evening) {
			e.key("esc")
			e.takeOf(2*time.Second, "vocal")
		}, "stopped at 0.0 | guitar *1:0.0–20.1 | >vocal *1:0.0–2.1"},
		{"space while somebody listens", func(e *evening) {
			e.key("enter")
			e.wait(2 * time.Second)
			e.key("space")
		}, "stopped at 0.0 | >guitar *1:0.0–20.1"},
		{"a new take while somebody listens", func(e *evening) {
			e.key("enter")
			e.wait(2 * time.Second)
			e.key("backspace")
			e.until(0)
			e.plays(2*time.Second, "guitar")
			e.key("space")
		}, "stopped at 0.0 | >guitar 1:0.0–20.1 *2:0.0–2.0"},
		{"the song is over and nobody plays", func(e *evening) {
			e.key("space")
			e.until(0)
			e.plays(10*time.Second, "bass")
			e.wait(15 * time.Second)
			e.key("space")
			e.wait(3 * time.Second)
		}, "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:0.0–10.1"},
		{"somebody goes on after the end of the song", func(e *evening) {
			e.key("space")
			e.until(0)
			e.plays(30*time.Second, "bass")
			e.wait(10 * time.Second)
		}, "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:0.0–30.1"},
		{"three microphones are one layer", func(e *evening) { e.takeOf(2*time.Second, "overhead-left", "overhead-right") }, "stopped at 0.0 | guitar *1:0.0–20.1 | >overhead *1:0.0–2.1"},
		{"the same input again", func(e *evening) { e.takeOf(2*time.Second, "guitar") }, "stopped at 0.0 | guitar *1:0.0–20.1 | >guitar 2 *1:0.0–2.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := guitarThen(t)
			c.do(e)
			if got := e.log(); got != c.want {
				t.Errorf("the song is\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// The recorder of the evening began to save 2 seconds after the first press, and
// the count-in takes 2.4 seconds. The round trip is 288 frames.
func TestATakeIsAtItsPlaceInTheFiles(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	take := e.song().Spec.Takes[0]
	began := int64(e.playedAt.Sub(e.startedAt).Seconds()*songRate) + 115200
	if take.At != 0 || take.From != began+roundTripFrames || take.Recording.UID != "uid-of-desk-2026-12-21-200102" {
		t.Errorf("the take is %+v, want it from the frame %d", take, began+roundTripFrames)
	}
	if len(e.f.songs) != 1 || e.song().Spec.Grid == nil || e.song().Spec.Grid.BeatsPerMinute != 100 {
		t.Errorf("the song has the grid %+v, want the tempo of its count-in", e.song().Spec.Grid)
	}
}

func TestATakeIsWrittenWhileSomebodyPlaysIt(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("space")
	e.until(0)
	e.loud["bass"] = -20
	e.wait(time.Second)
	if takes := e.song().Spec.Takes; len(takes) != 2 || takes[1].Frames != nil || !slices.Equal(takes[1].Inputs, []string{"bass"}) {
		t.Fatalf("the takes in the song are %+v, want the second one without an end", takes)
	}
	if e.load.Layers[0].ID != "l1" || len(e.load.Layers) != 1 {
		t.Errorf("the player has %+v, want only the guitar", e.load.Layers)
	}
	e.key("space")
	if takes := e.song().Spec.Takes; len(takes) != 2 || takes[1].Frames == nil {
		t.Errorf("the takes in the song are %+v, want the end of the second one", takes)
	}
}

func TestASongWithoutAClickHasNoTempoAfterItsFirstLayer(t *testing.T) {
	t.Parallel()
	e := newSongOpened(t)
	e.key("k", "k", "c")
	e.takeOf(5*time.Second, "guitar")
	song := e.song()
	if song.Spec.Click != nil || song.Spec.Grid != nil {
		t.Errorf("the song has %+v and %+v, want no click and no grid", song.Spec.Click, song.Spec.Grid)
	}
	e.key("space")
	if e.command.At == nil || *e.command.From != -4*songRate {
		t.Errorf("the next take is %+v, want 4 seconds before it", e.command)
	}
}

// The first take decides that the song has no click, and the next one can begin
// before the API server has that.
func TestTheNextTakeOfASongWithoutAClickBeginsBeforeTheFirstOneIsWritten(t *testing.T) {
	t.Parallel()
	e := newSongOpened(t)
	e.key("k", "k", "c", "space")
	e.until(1)
	e.plays(5*time.Second, "guitar")
	e.holding = true
	e.key("backspace")
	e.wait(time.Second)
	if next, moves := e.p.due(e.f); next != lineGap || !moves {
		t.Errorf("the next tick comes in %v (%v), want %v, because the lead-in has no beats", next, moves, lineGap)
	}
}

func TestABreakOfAClockMakesTwoTakes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		broken func(e *evening)
		want   string
	}{
		{"the player's", func(e *evening) {
			at := *e.f.player.At
			e.anchors = append(slices.Clone(e.anchors), playerAnchor{At: at, ID: 52, Cookie: eveningClock, Position: e.inputClock() + 480, Doubt: .2})
		}, "stopped at 0.0 | guitar *1:0.0–20.1 | >bass 1:0.0–2.0 *2:2.0–4.0/1"},
		{"the recorder's", func(e *evening) { e.startedAt = e.startedAt.Add(-10 * time.Millisecond) }, "stopped at 0.0 | guitar *1:0.0–20.1 | >bass 1:0.0–2.0 *2:2.0–4.0/1"},
		{"less than a millisecond", func(e *evening) { e.startedAt = e.startedAt.Add(-time.Millisecond / 2) }, "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:0.0–4.0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := guitarThen(t)
			e.key("space")
			e.until(0)
			e.plays(2*time.Second, "bass")
			c.broken(e)
			e.plays(2*time.Second, "bass")
			e.key("space")
			if got := e.log(); got != c.want {
				t.Errorf("the song is\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

func TestThePlaceOfATakeGetsBetterAfterItsEnd(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("space")
	e.until(0)
	e.plays(2*time.Second, "bass")
	before := e.song().Spec.Takes[1].From
	e.key("space")
	e.f.player.Anchors = []playerAnchor{{At: e.anchors[0].At, ID: 52, Cookie: eveningClock, Position: e.anchors[0].Position + 12, Doubt: .1}}
	e.carry(e.p.tick(e.f))
	if got := e.song().Spec.Takes[1]; got.From != before+12 || got.At != 0 {
		t.Errorf("the take is at %d from %d, want 12 frames after %d", got.At, got.From, before)
	}
}

func TestATakeWithoutAComparedClockSaysThatItCanBeLate(t *testing.T) {
	t.Parallel()
	cases := map[string][]playerAnchor{
		"no anchor":               nil,
		"another clock":           {{ID: 51, Cookie: eveningClock}},
		"a clock that isn't sure": {{ID: 52, Cookie: eveningClock, At: -115200, Position: 4896000, Doubt: 4}},
	}
	for name, anchors := range cases {
		t.Run(name, func(t *testing.T) {
			e := guitarThen(t)
			e.key("space")
			e.anchors = anchors
			e.until(0)
			e.plays(2*time.Second, "bass")
			e.key("space")
			_, message := e.p.draw(e.f)
			if takes := e.song().Spec.Takes; len(takes) != 2 || !strings.HasPrefix(message, "This take may be") {
				t.Errorf("the song has %d takes with the message %q, want 2 and a warning", len(takes), message)
			}
		})
	}
}

func TestATakeThatWaitsForTheRecorder(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"cancelled", func(e *evening) {
			e.wait(time.Second)
			e.key("space")
			e.wait(5 * time.Second)
		}, "stopped at 0.0 >click"},
		{"not cancelled by a second press at once", func(e *evening) {
			e.wait(200 * time.Millisecond)
			e.key("space")
		}, "waiting at 0.0"},
		{"for too long", func(e *evening) {
			e.startedAt = e.f.now.Add(time.Hour)
			e.wait(20 * time.Second)
		}, "stopped at 0.0 >click"},
		{"and there is no recorder", func(e *evening) { e.p.recordingFailed(e.f, "No room") }, "stopped at 0.0 >click"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newSongOpened(t)
			e.key("space")
			c.do(e)
			if got := e.log(); got != c.want {
				t.Errorf("the song is\n%s\nwant\n%s", got, c.want)
			}
			if asked := effectsOf[startRecording](e); len(asked) != 1 {
				t.Errorf("asked for %d Recordings, want one", len(asked))
			}
			if len(e.f.songs) != 0 {
				t.Errorf("wrote %d songs without a take", len(e.f.songs))
			}
		})
	}
}

// Nothing that fails in a take loses what somebody played before.
func TestATakeOutlivesWhatFails(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
	}{
		{"another load came before control saw the end", func(e *evening) {
			e.silent = true
			at := e.f.player.At
			e.said(playerReady)
			e.f.player.At = at
			e.wait(time.Second)
		}},
		{"the recording ends", func(e *evening) {
			e.f.room = savedRoom{state: stateReady}
			e.wait(time.Second)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := guitarThen(t)
			e.key("space")
			e.until(0)
			e.plays(3*time.Second, "bass")
			c.do(e)
			if got, want := e.log(), "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:0.0–3.0"; got != want {
				t.Errorf("the song is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// The musician doesn't have to notice that the player is gone. What they play then is
// at its place, because the recorder's clock goes on.
func TestATakeGoesOnWithoutItsPlayer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		do      func(e *evening)
		message string
	}{
		{"the player is gone", func(e *evening) { e.f.player = nil }, "Still recording, but you can't hear the layers. The player isn't responding"},
		{"the player comes back without the run", func(e *evening) { e.f.player = &playerState{State: playerReady} }, "Still recording, but you can't hear the layers. The player isn't responding"},
		{"the player can't play", func(e *evening) {
			e.said(playerFailed)
			e.f.player.Message = "The Sink is gone"
		}, "Still recording, but you can't hear the layers. The Sink is gone"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := guitarThen(t)
			e.key("space")
			e.until(0)
			e.plays(3*time.Second, "bass")
			e.silent = true
			c.do(e)
			e.wait(4 * time.Second)
			page, message := e.p.draw(e.f)
			if page.Header.State != "Recording" || message != c.message {
				t.Errorf("the page has %s with the message %q, want a take with %q", page.Header.State, message, c.message)
			}
			e.plays(3*time.Second, "bass")
			e.key("space")
			if got, want := e.log(), "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:0.0–10.0"; got != want {
				t.Errorf("the song is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// Without an anchor, nobody knows where the take goes on. What was played before is
// kept, at the place that the last lines of the two programs say.
func TestThePlayerIsGoneBeforeItComparedTheClocks(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("space")
	e.anchors = nil
	e.until(0)
	e.plays(3*time.Second, "bass")
	e.silent, e.f.player = true, nil
	e.wait(5 * time.Second)
	if got, want := e.log(), "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:0.0–3.0"; got != want {
		t.Errorf("the song is\n%s\nwant\n%s", got, want)
	}
}

// The Sink comes back, and the player says that its run is over. The take isn't.
func TestATakeGoesOnAfterThePlayerIsBack(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("space")
	e.until(0)
	e.plays(3*time.Second, "bass")
	e.silent = true
	at := e.f.player.At
	e.said(playerFailed)
	e.f.player.At = at
	e.plays(2*time.Second, "bass")
	e.said(playerStopped)
	e.f.player.At = at
	e.plays(2*time.Second, "bass")
	e.key("space")
	if got, want := e.log(), "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:0.0–7.0"; got != want {
		t.Errorf("the song is\n%s\nwant\n%s", got, want)
	}
}

// A connection that breaks for a moment is no news, because the player plays on.
func TestABreakOfTheConnectionInATake(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("space")
	e.until(0)
	e.plays(3*time.Second, "bass")
	line := e.f.player
	e.silent, e.f.player = true, nil
	e.wait(500 * time.Millisecond)
	if _, message := e.p.draw(e.f); message != "" {
		t.Errorf("the message is %q after half a second", message)
	}
	e.silent, e.f.player = false, line
	e.plays(2*time.Second, "bass")
	e.key("space")
	if got, want := e.log(), "stopped at 0.0 | guitar *1:0.0–20.1 | >bass *1:0.0–5.5"; got != want {
		t.Errorf("the song is\n%s\nwant\n%s", got, want)
	}
}

// The player compared the clocks for longer when it stopped, and a load was sent
// right after that.
func TestThePlaceGetsBetterAlsoAfterAnotherLoad(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("space")
	e.until(0)
	e.plays(3*time.Second, "bass")
	e.key("space")
	take := e.song().Spec.Takes[1]
	e.anchors = []playerAnchor{{At: e.anchors[0].At, ID: 52, Cookie: eveningClock, Position: e.anchors[0].Position + 12, Doubt: .1}}
	e.silent = true
	e.said(playerReady)
	e.wait(100 * time.Millisecond)
	if got := e.song().Spec.Takes[1].From; got != take.From+12 {
		t.Errorf("the take begins at the frame %d, want %d", got, take.From+12)
	}
}

func TestAPlayerThatNeverStarts(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.silent = true
	e.key("enter")
	e.f.player = &playerState{State: playerReady}
	e.wait(6 * time.Second)
	if _, message := e.p.draw(e.f); e.log() != "stopped at 0.0 | >guitar *1:0.0–20.1" || message == "" {
		t.Errorf("the song is %s with the message %q, want it stopped and a message", e.log(), message)
	}
}

func TestWithoutLevelsATakeIsKept(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("backspace")
	e.f.inputs = nil // Then no line has a level.
	e.until(3)
	e.key("space")
	if got, want := e.log(), "stopped at 0.0 | >guitar 1:0.0–20.1 *2:0.0–3.0"; got != want {
		t.Errorf("the song is\n%s\nwant\n%s", got, want)
	}
}

// control starts again in the middle of a take. The Recording names the song.
func TestTheSongOfARunningRecordingOpensAgain(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("space")
	e.until(0)
	e.plays(3*time.Second, "bass")
	e.p = &pages{}
	e.wait(time.Second)
	page, _ := e.p.draw(e.f)
	if page.Name != pageSong || page.Header.State != "Between takes" || len(page.Rows) != 4 {
		t.Errorf("the page is %+v, want the song with two layers", page)
	}
}

func TestThePlayerGetsTheSongBeforeTheCommand(t *testing.T) {
	t.Parallel()
	e := opened(t, oldSong("", 10, "guitar", "bass"))
	e.did = nil
	e.p.song.load, e.p.song.mix = nil, nil
	e.key("enter")
	if len(e.did) != 3 {
		t.Fatalf("the effects are %+v, want the load, the mix, and the command", e.did)
	}
	_, load := e.did[0].(playerLoad)
	_, mix := e.did[1].(playerMix)
	command, play := e.did[2].(playerCommand)
	if !load || !mix || !play || command.Do != playListen {
		t.Errorf("the effects are %+v, want the load, the mix, and the command", e.did)
	}
	if got := e.load.Recordings; len(got) != 1 || got[0].Directory == "" {
		t.Errorf("the recordings are %+v, want the directory in the archive", got)
	}
}

func TestAPlayerThatPlaysToTheEnd(t *testing.T) {
	t.Parallel()
	e := opened(t, oldSong("", 10, "guitar"))
	e.key("enter")
	e.wait(11 * time.Second)
	e.key("space")
	e.wait(time.Second)
	if got, want := e.log(), "stopped at 0.0 | >guitar *1:0.0–10.0"; got != want {
		t.Errorf("the song is %s, want %s, because somebody only wanted to stop it", got, want)
	}
	e.wait(2 * time.Second)
	e.key("space")
	if got := e.log(); got != "waiting at 0.0 | guitar *1:0.0–10.0" {
		t.Errorf("the song is %s, want a take that waits", got)
	}
}

func TestTheLayerThatSomebodyPlaysAgainIsHeardUntilItsPlace(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("right", "backspace")
	if e.command.Do != playTake || e.command.Silent != "l1" || *e.command.At != 115200 || *e.command.From != 0 || *e.command.BeatOne != 0 {
		t.Errorf("the command is %+v, want a take over the guitar from the second bar", e.command)
	}
}

// The microphone hears the guitar's layer from the loudspeakers, louder than the
// bass beside it.
func TestTheNotesOfALayerAreNotANewOne(t *testing.T) {
	t.Parallel()
	e := newSongOpened(t)
	e.key("space")
	e.until(0)
	e.f.pitches = map[string]float64{"guitar": 220}
	e.plays(10*time.Second, "guitar")
	e.key("space")
	e.wait(2 * time.Second)
	e.key("space")
	e.until(0)
	e.f.pitches = map[string]float64{"vocal": 220, "bass": 82}
	e.loud["bass"] = -30
	e.plays(8*time.Second, "vocal")
	e.key("space")
	if got := e.song().Spec.Takes[1].Inputs; !slices.Equal(got, []string{"bass"}) {
		t.Errorf("the take has the inputs %v, want the bass", got)
	}
}

// The watch shows the end of a Recording a moment after the key.
func TestATakeRightAfterEscGetsARecordingOfItsOwn(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	room := e.f.room
	e.key("esc")
	e.f.room = room
	e.key("space")
	if got := e.log(); !strings.HasPrefix(got, "waiting") {
		t.Errorf("the song is %s, want a take that waits", got)
	}
	if asked := effectsOf[startRecording](e); len(asked) != 2 {
		t.Errorf("asked for %d Recordings, want two", len(asked))
	}
}
