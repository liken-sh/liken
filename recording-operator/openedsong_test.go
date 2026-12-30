package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// Somebody else changes the same Song between a key and its write.
func TestAChangeIsMadeAgainOnANewerSong(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar", "bass"))
	e.holding = true
	e.key("1", "-")
	newer := copyOf(e.f.songs[0])
	newer.Spec.Title, newer.Metadata.Generation = "Paper Lanterns", newer.Metadata.Generation+1
	newer.Spec.Layers = append(newer.Spec.Layers, recording.Layer{ID: "l9", Name: "vocal"})
	e.f.songs = []recording.Song{*newer}
	e.wait(100 * time.Millisecond)
	if view := e.p.song.view(); view.Spec.Title != "Paper Lanterns" || !view.Spec.Layers[0].Muted || view.Spec.Click.BeatsPerMinute != 99 {
		t.Errorf("the page has %+v, want both changes", view.Spec)
	}
	e.holding = false
	e.carry(e.p.answer(e.f, e.land(e.held[0])))
	if got := e.song().Spec; got.Title != "Paper Lanterns" || !got.Layers[0].Muted || got.Click.BeatsPerMinute != 99 || len(got.Layers) != 3 {
		t.Errorf("the Song has %+v, want both changes", got)
	}
	if len(e.p.song.waiting) != 0 {
		t.Errorf("%d changes still wait", len(e.p.song.waiting))
	}
}

// The schema refuses some changes, such as another Recording for a take.
func TestTheClusterTakesEveryWrite(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("space")
	e.until(-1)
	e.plays(4*time.Second, "overhead-left", "overhead-right")
	e.key("backspace")
	e.until(1)
	e.plays(2*time.Second, "bass")
	e.key("space", "right", "f", "f", "n", "l", "o", "enter", "delete", "delete", "backspace")
	e.until(5)
	e.plays(2*time.Second, "bass")
	e.key("space", "i", "x", "t", "s", "m", "-", "r", "r", "k", "c")
	if len(e.writes) < 15 {
		t.Fatalf("there are %d writes, want one for each key", len(e.writes))
	}
	expectErrors(t, validateObject(t, served(t, e.writes[0][1]), nil), "")
	for _, write := range e.writes[1:] {
		expectErrors(t, validateObject(t, served(t, write[1]), served(t, write[0])), "")
	}
}

func TestAnEditCanBeMadeTwice(t *testing.T) {
	t.Parallel()
	take := recording.Take{ID: "t2", Number: 1, Layer: "l2", Inputs: []string{"bass"}, Frames: new(int64(48000))}
	edits := map[string]songEdit{
		"a mute": muteLayer("l1", true), "a solo": soloLayer("l1", true), "another take": chooseTake("l1", "t1"), "a take thrown away": throwAway("t1", true),
		"a deleted layer": deleteLayer("l1", true), "a name for a layer": nameLayer("l1", "lead"), "a name for the song": nameSong("Lantern Walk"),
		"a new layer": keptTake{layer: recording.Layer{ID: "l2", Name: "bass", Take: "t2"}, fresh: true, takes: []recording.Take{take}}.edit,
		"a section":   addSection(recording.Section{Letter: "B", At: 48000}), "a name for a section": nameSection("A", "verse"), "no section": removeSection("A"),
		"nothing that is there": change([]songEdit{muteLayer("l7", true), throwAway("t7", true), chooseTake("l7", "t1"), nameSection("Q", "verse"), removeSection("Q")}),
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			once, twice := withChorus("guitar"), withChorus("guitar")
			edit(&once.Spec)
			edit(&twice.Spec)
			edit(&twice.Spec)
			if got, want := indented(t, twice.Spec), indented(t, once.Spec); got != want {
				t.Errorf("twice makes\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestATakeIsSentUntilItLandsAndAnotherKeyIsNot(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.refusing = true
	e.key("space")
	e.until(0)
	e.plays(2*time.Second, "bass")
	e.key("space", "1")
	e.wait(time.Minute)
	if got := len(e.song().Spec.Takes); got != 1 {
		t.Fatalf("the Song has %d takes, want one", got)
	}
	e.refusing = false
	e.wait(10 * time.Second)
	song := e.song()
	if len(song.Spec.Takes) != 2 || song.Spec.Layers[0].Muted {
		t.Errorf("the Song has %+v, want the second take and no mute", song.Spec)
	}
}

func TestACreateWhoseAnswerIsLost(t *testing.T) {
	t.Parallel()
	e := newSongOpened(t)
	e.holding = true
	e.takeOf(2*time.Second, "guitar")
	e.holding = false
	e.land(e.held[0])
	e.carry(e.p.answer(e.f, songAnswer{ID: e.held[0].ID, Complaint: "The song isn't written: no answer"}))
	e.wait(10 * time.Second)
	if len(e.f.songs) != 1 || e.song().Spec.Takes[0].Frames == nil || len(e.p.song.waiting) != 0 {
		t.Errorf("there are %d songs with the take %+v, want one with its end", len(e.f.songs), e.song().Spec.Takes)
	}
}

func TestATakeOfAClosedSongStillLands(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.refusing = true
	e.key("space")
	e.until(0)
	e.plays(2*time.Second, "bass")
	e.key("space", "esc", "esc")
	e.wait(time.Second)
	e.refusing = false
	e.wait(10 * time.Second)
	if got := len(e.f.songs[0].Spec.Takes); got != 2 || len(e.p.leaving) != 0 {
		t.Errorf("the Song has %d takes and %d songs wait, want 2 and none", got, len(e.p.leaving))
	}
}

func TestADeletedSongComesBackWithTheNextTake(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.f.songs = nil
	e.wait(time.Second)
	if len(e.f.songs) != 0 {
		t.Fatal("the Song is there again without a take")
	}
	e.takeOf(2*time.Second, "bass")
	if got := len(e.song().Spec.Layers); got != 2 {
		t.Errorf("the Song has %d layers, want both", got)
	}
}

func session(tracks ...string) recording.Recording {
	born := time.Date(2026, 12, 19, 20, 0, 0, 0, time.UTC)
	taken := &recording.Snapshot{Tracks: tracksNamed(tracks...)}
	r := recording.Recording{Metadata: recording.Metadata{Name: "desk-2026-12-19-200000", Namespace: "music", UID: "session-uid", CreationTimestamp: &born}}
	r.Status.Snapshot, r.Status.Length, r.Status.EndedAt = taken, "10m0s", new(born.Add(10*time.Minute))
	r.Status.Archive = recording.Archive{Directory: "desk/2026-12-19-2000", Markers: "abc"}
	return r
}

func TestASessionOpensAsASongThatNobodyWrote(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	e.f.sessions = []recording.Recording{session("guitar", "bass", "overhead-left", "overhead-right")}
	e.key("enter", "down", "enter")
	page, _ := e.p.draw(e.f)
	if page.Header.Action != "" || len(page.Rows) != 2 {
		t.Errorf("the page is %+v, want no layer and no take before the sounds are known", page)
	}
	e.f.sounds = map[string]map[string]soundSpan{"session-uid": {"guitar": spanOf(96000, 960000), "overhead-left": spanOf(144000, 1008000)}}
	e.wait(time.Second)
	if got, want := e.log(), "stopped at 0.0 | guitar *1:0.0–19.0 | >overhead *1:0.0–19.0"; got != want {
		t.Errorf("the song is\n%s\nwant\n%s", got, want)
	}
	if len(e.f.songs) != 0 {
		t.Error("opening the session wrote a Song")
	}
	if got := e.load.Recordings; len(got) != 1 || got[0].Directory != "desk/2026-12-19-2000" {
		t.Errorf("the player gets %+v, want the directory of the session", got)
	}
	e.key("m")
	if song := e.song(); song.Spec.Title != "" || !song.Spec.Layers[1].Muted || song.Spec.Takes[0].From != 96000 {
		t.Errorf("the Song has %+v, want the session with a muted layer", song.Spec)
	}
}

func TestWhichSessionsCanBecomeASong(t *testing.T) {
	t.Parallel()
	good := session("guitar")
	other := func(set func(*recording.Recording)) recording.Recording {
		r := session("guitar")
		r.Metadata.UID = "other"
		set(&r)
		return r
	}
	used := withChorus("guitar")
	used.Spec.Takes[0].Recording.UID = "used"
	all := []recording.Recording{
		other(func(r *recording.Recording) { r.Spec.Song = "harbor" }), other(func(r *recording.Recording) { r.Status.EndedAt = nil }),
		other(func(r *recording.Recording) { r.Status.Archive.Markers = "" }), other(func(r *recording.Recording) { r.Status.Snapshot = nil }),
		other(func(r *recording.Recording) { r.Metadata.UID = "used" }), good,
	}
	got := openSessions(all, []recording.Song{used})
	if len(got) != 1 || got[0].Metadata.UID != "session-uid" {
		t.Errorf("got %+v, want only the one that is over, archived, and free", got)
	}
}

func TestANewSongHasTheClickOfTheLastOne(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	before, last := withChorus("guitar"), withChorus("guitar")
	last.Metadata.UID, last.Metadata.CreationTimestamp = "last", new(e.f.now)
	last.Spec.Click = &recording.Click{BeatsPerMinute: 84, Beats: 3, Unit: 4, Muted: true, CountInBars: 2}
	e.f.songs = []recording.Song{last, before}
	want := recording.Click{BeatsPerMinute: 84, Beats: 3, Unit: 4, CountInBars: 2}
	if got := freshSong(e.f, "desk").Spec.Click; *got != want {
		t.Errorf("the click is %+v, want %+v", got, want)
	}
}

func TestTheWaveOfALayerChangesOnlyWithItsSound(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar"))
	wave := func() string {
		page, _ := e.p.draw(e.f)
		return page.Rows[1].Wave
	}
	first := wave()
	e.key("m", "-")
	if wave() != first {
		t.Error("a mute changes the wave")
	}
	if layer := e.p.layersOfWaves()[first]; layer != "l1" {
		t.Errorf("the wave %s is of the layer %q, want l1", first, layer)
	}
	e.key("i")
	if wave() == first {
		t.Error("another input has the same wave")
	}
	if _, known := e.p.layersOfWaves()[first]; known {
		t.Error("the old wave is still known")
	}
}

// One side of a pair alone would be silent on the other side.
func TestTheSidesOfATake(t *testing.T) {
	t.Parallel()
	cases := []struct {
		inputs []string
		want   string
	}{
		{[]string{"drum-left", "drum-right"}, "drum-left 1 0, drum-right 0 1"},
		{[]string{"drum-left", "kick"}, "drum-left 1 1, kick 1 1"},
		{[]string{"drum-left", "over-right"}, "drum-left 1 1, over-right 1 1"},
		{[]string{"over-right", "vocal", "over-left"}, "over-right 0 1, vocal 1 1, over-left 1 0"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.inputs, " and "), func(t *testing.T) {
			var got []string
			for _, name := range c.inputs {
				left, right := sideOf(&recording.Take{Inputs: c.inputs}, name)
				got = append(got, fmt.Sprintf("%s %g %g", name, left, right))
			}
			if text := strings.Join(got, ", "); text != c.want {
				t.Errorf("the sides are %s, want %s", text, c.want)
			}
		})
	}
}

func TestThePlayerGetsNoNewLoadBecauseTheFilesGrow(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.did = nil
	e.wait(10 * time.Second)
	if loads := effectsOf[playerLoad](e); len(loads) != 0 {
		t.Errorf("the player got %d loads for the same layers", len(loads))
	}
	e.key("space")
	e.until(0)
	e.plays(2*time.Second, "bass")
	e.key("space")
	e.wait(time.Second)
	last := *e.load
	if len(last.Layers) != 2 || last.Recordings[0].Frames < needed(last, last.Recordings[0].UID) {
		t.Errorf("the player has %+v, want both layers and enough of the file", last)
	}
	if !slices.IsSortedFunc(effectsOf[playerLoad](e), func(a, b playerLoad) int { return int(a.Generation - b.Generation) }) {
		t.Error("the generations of the loads go down")
	}
}
