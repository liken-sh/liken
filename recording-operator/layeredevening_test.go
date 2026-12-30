package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// The names of the first session and the first song of an evening. The keys come
// some seconds after sessionStart.
const (
	eveningSession = "practice-2026-12-21-191507"
	eveningSong    = eveningSession
)

// A new song, a take, a new take, a second layer, a mute and a solo, a section, a
// take over from there, another input, the way out, and the song on its page
// again. What control writes is all that the plan says, and no key more.
func TestAWholeEvening(t *testing.T) {
	t.Parallel()
	const (
		theSong    = "PATCH songs/" + eveningSong
		theSession = "PATCH recordings/" + eveningSession
	)
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.goOn(second)
		r.expectWrites(t)

		r.takeOf(t, "space", 10*second, "kick")
		r.expectSong(t, "| kick *1:0.0+10 ")
		r.expectWrites(t, "POST recordings", "POST songs", theSong)

		r.takeOf(t, "backspace", 8*second, "kick")
		r.expectSong(t, "| kick 1:0.0+10 *2:0.0+8 ")
		r.takeOf(t, "space", 6*second, "vocal")
		r.expectSong(t, "| kick 1:0.0+10 *2:0.0+8 | vocal *1:0.0+6 ")
		r.expectWrites(t, theSong)

		r.key("1", "s")
		r.goOn(second)
		r.expectSong(t, "| kick muted 1:0.0+10 *2:0.0+8 | vocal solo *1:0.0+6 ")
		r.key("1", "s")

		r.key("right", "right", "f")
		r.goOn(second)
		if sections := r.songs(t)[0].Spec.Sections; len(sections) != 1 || sections[0].At != 2*115200 {
			t.Errorf("the sections are %+v, want one at the third bar", sections)
		}
		r.takeOf(t, "backspace", 3*second, "vocal")
		r.expectSong(t, "| kick 1:0.0+10 *2:0.0+8 | vocal 1:0.0+6 *2:4.8+3 ")
		r.expectNothingLost(t)

		r.key("i")
		r.goOn(second)
		song := r.songs(t)[0]
		if inputs := song.Take(song.Spec.Layers[1].Take).Inputs; strings.Join(inputs, " ") == "vocal" {
			t.Errorf("the take still has the inputs %q", inputs)
		}
		r.expectWrites(t, theSong)

		r.key("esc")
		r.goOn(2 * second)
		r.expectRecordings(t, 1, 0)
		r.key("esc")
		r.goOn(second)
		r.expectWrites(t, theSession)
		loads := r.recorders.player.puts("/load")
		if last := loads[len(loads)-1]; last.body != "" || r.recorders.player.song != nil {
			t.Errorf("the player still has a song. The last request is %+v", last)
		}
		if page := r.picture(t).Page; page == nil || page.Name != pageMain {
			t.Errorf("the page is %+v, want the main page", page)
		}

		before := layersIn(r.songs(t)[0])
		r.key("enter", "enter")
		r.goOn(second)
		page := r.picture(t).Page
		if page == nil || page.Name != pageSong || len(page.Rows) != 4 || page.Rows[1].Name != "kick" || page.Chart.Places[1].At != 4.8 {
			t.Errorf("the page is %+v, want the song with its two layers and its section", page)
		}
		if held := r.recorders.player.song; held == nil || len(held.Layers) != 2 {
			t.Errorf("the player has %+v, want the song", held)
		}
		r.expectSong(t, before)
		r.expectWrites(t)
	})
}

// A take follows the click of its song. With the clock, its session would save the
// notes of sequencers that don't play.
func TestTheSessionOfASongHasNoClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t, func(w *world) { w.api.put(recordersKind, practice(layering, clocking)) })
		r.key("enter")
		r.goOn(second)
		r.takeOf(t, "space", 5*second, "kick")
		if held := stored[recording.Recording](t, r.api, recordingsKind, namespace+"/"+eveningSession); held.Spec.Song != eveningSong || held.Spec.Clock != nil {
			t.Errorf("the session is %+v, want the song and no clock", held.Spec)
		}
	})
}

// The mixer has the mute, and a take while an input is muted is saved as any
// other.
func TestADigitMutesAnInputAtTheMixer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.hit(keyNamed("2").code)
		if row := r.picture(t).Page.Rows[1]; row.Name != "overheads" || row.Muted {
			t.Errorf("the row is %+v before the mixer said anything", row)
		}
		r.goOn(second)
		if row := r.picture(t).Page.Rows[1]; !row.Muted {
			t.Errorf("the row is %+v, want it muted", row)
		}
		r.expectWrites(t, "PATCH mixers/"+rackKey)
		r.key("2", "2", "2")
		r.goOn(second)
		if row := r.picture(t).Page.Rows[1]; row.Muted {
			t.Errorf("the row is %+v after four presses in all", row)
		}
	})
}

// The recorder and the player go on, so the music does too. The takes are in the
// Song when the API server is back.
func TestTheAPIServerGoesAwayInTheMiddleOfATake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		r.key("space")
		r.until(t, "a take", isTaking)
		r.plays(2*second, "vocal")
		r.api.server.SetDown(true)
		r.plays(4*second, "vocal")
		r.key("space")
		r.goOn(8 * second)
		r.expectPicture(t, stateRecording, "take isn't in the song yet")
		r.takeOf(t, "space", 5*second, "overhead-left", "overhead-right")
		r.api.server.SetDown(false)
		r.goOn(40 * second)
		r.expectSong(t, "| kick *1:0.0+5 | vocal *1:0.0+6 | overheads *1:0.0+5 ")
		r.expectNothingLost(t)
		r.expectRecordings(t, 1, 1)
		if message := r.picture(t).Message; message != "" {
			t.Errorf("the message is %q after the takes landed", message)
		}
	})
}

// Somebody plays on without the layers. The room is still being saved, so the take
// ends when they say so.
func TestThePlayerDiesAndTheTakeIsThere(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		r.key("space")
		r.until(t, "a take", isTaking)
		r.plays(4*second, "vocal")
		r.recorders.player.kill()
		r.plays(3*second, "vocal")
		r.expectPicture(t, stateRecording, "Still recording, but you can't hear the layers")
		r.recorders.player.revive()
		r.plays(3*second, "vocal")
		r.goOn(second)
		r.key("space")
		r.goOn(second)
		r.expectSong(t, "| kick *1:0.0+5 | vocal *1:0.0+10 ")
		r.expectRecordings(t, 1, 1)
		r.takeOf(t, "space", 5*second, "overhead-left", "overhead-right")
		r.expectSong(t, "| kick *1:0.0+5 | vocal *1:0.0+10 | overheads *1:0.0+5 ")
		r.expectNothingLost(t)
	})
}

// The new program finds the song through the Recording, and ends the run that
// nobody follows.
func TestControlStartsAgainInTheMiddleOfATake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		r.key("space")
		r.until(t, "a take", isTaking)
		r.plays(4*second, "vocal")
		r.endControl()
		r.startControl(t)
		r.goOn(5 * second)
		if page := r.picture(t).Page; page == nil || page.Name != pageSong || len(page.Rows) != 4 {
			t.Errorf("the page is %+v, want the song", page)
		}
		if run := r.recorders.player.run; run != nil && !r.recorders.player.ended {
			t.Errorf("the player still plays %+v", run)
		}
		r.takeOf(t, "space", 5*second, "overhead-left", "overhead-right")
		r.expectSong(t, "| kick *1:0.0+5 | vocal *1:0.0+open | overheads *1:0.0+5 ")
		r.expectNothingLost(t)
		r.expectRecordings(t, 1, 1)
	})
}

func TestAForgottenSongStopsItsRecording(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		wait(29 * time.Minute)
		r.expectRecordings(t, 1, 1)
		for range 60 {
			wait(second)
		}
		r.expectRecordings(t, 1, 0)
		r.expectPicture(t, stateReady, "after 30 minutes without playing")
	})
}

// The number of a count-in changes with the click, and not with the next line that
// comes for another reason.
func TestTheCountInHasALineForEachBeat(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newLayeredRoom(t)
		r.key("enter")
		r.takeOf(t, "space", 5*second, "kick")
		r.mu.Lock()
		first := len(r.lines)
		r.mu.Unlock()
		r.key("space")
		r.until(t, "a take", isTaking)
		seen, last := []int{}, 0.0
		for _, line := range r.linesAfter(t, first) {
			if line.Page.Count == nil || len(seen) > 0 && seen[len(seen)-1] == line.Page.Count.Number {
				continue
			}
			// A beat of the tempo 100 has 600 ms, and the first number is there for
			// less, because a number comes a little early.
			if len(seen) > 1 && (line.Now-last < 598 || line.Now-last > 602) {
				t.Errorf("the number %d came %.0f ms after the one before", line.Page.Count.Number, line.Now-last)
			}
			seen, last = append(seen, line.Page.Count.Number), line.Now
		}
		if len(seen) != 4 || seen[0] != 1 || seen[3] != 4 {
			t.Errorf("the numbers are %v, want 1 to 4", seen)
		}
	})
}
