package main

// Every example of a page that the screen is tested with comes out of an evening
// here, so the two programs can't drift apart.

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// withChorus is a song with a chorus after 24 seconds.
func withChorus(layers ...string) recording.Song {
	song := oldSong("Harbor Lights", 47.4, layers...)
	song.Spec.Sections = []recording.Section{{Letter: "A", Name: "chorus", At: 24 * songRate}}
	return song
}

// saving lets the room be saved for the open song, with nobody playing.
func (e *evening) saving() *evening {
	e.key("space")
	e.wait(time.Second)
	e.key("space")
	e.wait(3 * time.Second)
	return e
}

// waves gives the layers the versions that an example has.
func (e *evening) waves(versions map[string]int64) *evening {
	for id, version := range versions {
		e.p.song.wave(id, version)
	}
	return e
}

func (s *openedSong) wave(id string, version int64) {
	song := s.heardSong()
	s.waveOf(song, *layerIn(song, id))
	s.waves[id] = layerWave{sound: s.waves[id].sound, version: version}
}

func newSongOpened(t *testing.T) *evening {
	e := newEvening(t)
	e.key("enter", "enter")
	return e
}

var guitars = map[string]int64{"l1": 4, "l2": 7}

// boathouse is a long song with more layers than digits.
func boathouse(t *testing.T) *evening {
	song := oldSong("Boathouse Lamp", 101.5, "guitar", "guitar 2", "bass", "vocal", "vocal 2", "vocal 3", "overhead", "guitar 3", "guitar 4", "bass 2", "vocal 4", "vocal 5", "guitar 5", "vocal 6")
	song.Spec.Click.Muted = true
	song.Spec.Sections = []recording.Section{{Letter: "A", Name: "verse", At: 24 * songRate}, {Letter: "B", Name: "chorus", At: 72 * songRate}}
	e := opened(t, song)
	versions := map[string]int64{}
	for index, layer := range song.Spec.Layers {
		versions[layer.ID] = int64(20 + index)
	}
	return e.waves(versions)
}

// theLitLayer has a layer with three takes, one that nobody hears, and one that is
// thrown away.
func theLitLayer(t *testing.T) *evening {
	song := withChorus("guitar", "guitar 2", "vocal")
	song.Spec.Click.Muted, song.Spec.Layers[0].Muted, song.Spec.Takes[2].ThrownAway = true, true, true
	early := oldTake("t5", "l2", 2, 47.4, "guitar")
	early.At, early.Frames = -3*songRate, new(int64(50.4*songRate))
	song.Spec.Takes = append(song.Spec.Takes, early, oldTake("t6", "l2", 3, 47.4, "guitar"))
	song.Spec.Layers[1].Take = "t5"
	e := opened(t, song).saving().waves(map[string]int64{"l1": 4, "l2": 12, "l3": 9})
	e.p.song.played["t5"] = heardRows{[]string{"guitar"}, []string{"overhead"}}
	e.key("up", "shift+right")
	return e
}

// songsOfTheWeek is the list with two songs and two old sessions.
func songsOfTheWeek(t *testing.T) *evening {
	e := newEvening(t)
	at := func(days int) *time.Time { return new(e.f.now.AddDate(0, 0, -days).Add(-time.Hour)) }
	second := oldSong("", 192, "guitar")
	second.Metadata.UID, second.Metadata.CreationTimestamp = "second-uid", at(1)
	e.f.songs = []recording.Song{withChorus("guitar", "guitar 2", "vocal"), second}
	e.f.sessions = []recording.Recording{
		{Metadata: recording.Metadata{Name: "desk-2026-12-19-190100", UID: "a", CreationTimestamp: at(2)}, Status: recording.Status{Length: "42m6s"}},
		{Metadata: recording.Metadata{Name: "desk-2026-12-18-190100", UID: "b", CreationTimestamp: at(3)}, Status: recording.Status{Length: "1h12m40s"}},
	}
	e.key("enter")
	return e
}

// namingGuitar2 has the field open that names the last of two guitars, at the
// chorus.
func namingGuitar2(t *testing.T) *evening {
	e := opened(t, withChorus("guitar", "guitar 2")).saving().waves(guitars)
	e.key("shift+right", "n")
	return e
}

// examplePages has the evening of each example.
func examplePages() map[string]func(t *testing.T) *evening {
	pages := map[string]func(t *testing.T) *evening{
		"main-ready": newEvening,
		"main-help": func(t *testing.T) *evening {
			e := newEvening(t)
			e.key("/")
			return e
		},
		"main-mute-refused": func(t *testing.T) *evening {
			e := newEvening(t)
			e.f.inputs[1].tracks[0].tap.Tap = "POST"
			e.key("down", "m")
			return e
		},
		"main-recording": func(t *testing.T) *evening {
			e := newEvening(t)
			e.key("down", "down", "down", "4")
			e.f.room = savedRoom{state: stateRecording, shown: &recording.Recording{}}
			return e
		},
		"main-split":  func(t *testing.T) *evening { return withPhoneMuted(t, true) },
		"main-direct": func(t *testing.T) *evening { return withPhoneMuted(t, false) },
		"main-recording-direct": func(t *testing.T) *evening {
			e := withPhoneMuted(t, false)
			e.key("down", "down", "down", "4")
			e.f.room = savedRoom{state: stateRecording, shown: &recording.Recording{}}
			return e
		},
		"songs": songsOfTheWeek,
		"songs-no-layers": func(t *testing.T) *evening {
			e := songsOfTheWeek(t)
			e.f.songs[1].Spec.Layers[0].Deleted = true
			return e
		},
		"songs-name": func(t *testing.T) *evening {
			e := songsOfTheWeek(t)
			e.key("n", "backspace", "backspace", "backspace", "backspace", "backspace", "backspace")
			return e
		},
		"songs-name-session": func(t *testing.T) *evening {
			e := songsOfTheWeek(t)
			e.key("down", "down", "n")
			e.types("Lantern Walk")
			return e
		},
		"song-new": newSongOpened,
		"song-starting": func(t *testing.T) *evening {
			e := newSongOpened(t)
			e.plays(time.Second, "guitar")
			e.key("space")
			e.wait(time.Second)
			return e
		},
		"song-count-in": func(t *testing.T) *evening {
			e := newSongOpened(t)
			e.plays(time.Second, "guitar")
			e.key("k", "space")
			e.until(-3)
			return e
		},
		"song-count-in-from-a-section": func(t *testing.T) *evening {
			song := withChorus("guitar", "guitar 2")
			song.Spec.Click.Muted = true
			e := opened(t, song).saving().waves(guitars)
			e.key("shift+right")
			e.plays(time.Second, "guitar")
			e.key("space")
			e.until(22.8)
			return e
		},
		"song-lead-in": func(t *testing.T) *evening {
			song := oldSong("Harbor Lights", 47.4, "guitar")
			song.Spec.Click, song.Spec.Grid = nil, nil
			e := opened(t, song).saving().waves(map[string]int64{"l1": 4})
			e.plays(time.Second, "vocal")
			e.wait(time.Second)
			e.key("space")
			e.until(-2.2)
			return e
		},
		"song-take":        aTakeOfGuitar2,
		"song-interrupted": aTakeOfGuitar2,
		"song-take-help": func(t *testing.T) *evening {
			e := aTakeOfGuitar2(t)
			e.key("/")
			return e
		},
		"song-take-over": func(t *testing.T) *evening {
			song := withChorus("guitar", "guitar 2")
			song.Spec.Takes = append(song.Spec.Takes, oldTake("t3", "l2", 2, 47.4, "guitar"))
			song.Spec.Layers[1].Take = "t3"
			e := opened(t, song).saving().waves(guitars)
			e.key("shift+right", "backspace")
			e.until(24)
			e.loud["guitar"] = -20
			e.until(27.9)
			return e
		},
		"song-take-click-muted": func(t *testing.T) *evening {
			song := withChorus("guitar", "guitar 2")
			song.Spec.Click.Muted, song.Spec.Layers[0].Soloed = true, true
			e := opened(t, song).saving().waves(guitars)
			e.plays(time.Second, "vocal")
			e.f.inputs[3].tracks[0].muted = new(true)
			e.key("space")
			e.until(0)
			e.loud["vocal"] = -20
			e.until(31.2)
			return e
		},
		"song-between-takes": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar", "guitar 2", "guitar 3")).saving().waves(map[string]int64{"l1": 4, "l2": 7, "l3": 9})
			e.plays(time.Second, "vocal")
			e.key("shift+right", "up", "up", "up")
			return e
		},
		"song-nothing-heard": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar", "guitar 2")).saving().waves(guitars)
			e.key("space")
			e.until(2)
			e.key("space")
			return e
		},
		"song-layer-lit":  theLitLayer,
		"song-name-empty": namingGuitar2,
		"song-name": func(t *testing.T) *evening {
			e := namingGuitar2(t)
			e.types("rhythm gui")
			return e
		},
		"song-name-long": func(t *testing.T) *evening {
			e := namingGuitar2(t)
			e.types("the low rhythm guitar with the old amplifier, second microphone")
			return e
		},
		"song-session-unknown": func(t *testing.T) *evening {
			e := oldSessionChosen(t)
			e.key("n")
			e.types("Lantern Walk")
			e.key("enter")
			return e
		},
		"song-layer-deleted": func(t *testing.T) *evening {
			song := withChorus("guitar", "guitar 2", "vocal")
			e := opened(t, song).saving().waves(map[string]int64{"l1": 4, "l2": 7, "l3": 9})
			e.key("up", "delete")
			return e
		},
		"song-listening": func(t *testing.T) *evening {
			e := boathouse(t)
			e.key("shift+right", "shift+right", "enter")
			for range 10 {
				e.key("up")
			}
			e.until(74.3)
			return e
		},
		"song-another-tempo": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar", "guitar 2")).waves(guitars)
			e.key("up", "up", "-", "-", "-", "-")
			return e
		},
		"song-tapping": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar")).waves(guitars1())
			e.key("b")
			return e
		},
		"song-help": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar", "guitar 2")).waves(guitars)
			e.key("up", "/")
			return e
		},
		"main-chords": func(t *testing.T) *evening {
			e := withPhoneMuted(t, true)
			e.plays2s("Dm G C", "Am", "F")
			return e
		},
		"main-chords-not-sure": func(t *testing.T) *evening {
			e := withPhoneMuted(t, true)
			e.f.chords = heardOf(e.f.now.Add(-7*time.Second), "Dm0 G1 C3 ?5")
			e.f.chords[0].soundedAt = e.f.now
			return e
		},
		"main-chords-form": func(t *testing.T) *evening {
			e := withPhoneMuted(t, true)
			e.plays2s("Dm G C", "Am", "F")
			e.fourBars(1)
			return e
		},
		"main-chords-12-bars": func(t *testing.T) *evening {
			e := withPhoneMuted(t, true)
			e.plays2s("E7", "A7", "E7")
			e.twelveBars(4.3)
			return e
		},
		"main-chords-not-the-loop": func(t *testing.T) *evening {
			e := aBandWithALoop(t, "Dm", "A7", "Bb", "C")
			e.plays2s("Dm G C", "Am", "F")
			return e
		},
		// The line of this one has no_pads, and the page is as always.
		"main-pads-lost": func(t *testing.T) *evening {
			e := newEvening(t)
			padded(e.f.recorder)
			e.f.padsLost = true
			return e
		},
		"main-help-pads": func(t *testing.T) *evening {
			e := newEvening(t)
			e.f.recorder.Spec.Pads = &recording.Pads{Port: "keys", Channel: 10}
			e.key("/")
			return e
		},
		"song-help-pads": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar", "guitar 2")).waves(guitars)
			e.f.recorder.Spec.Pads = &recording.Pads{Port: "keys", Channel: 10}
			e.key("up", "/")
			return e
		},
		"song-player-failed": func(t *testing.T) *evening {
			e := opened(t, withChorus("guitar", "guitar 2")).waves(guitars)
			e.f.player = &playerState{State: playerFailed, Message: "The Sink liken.audio.card0-pcm0p is gone. Check that the mixer is on"}
			return e
		},
	}
	maps.Copy(pages, clockExamples())
	return pages
}

func TestTheExamplesOfThePages(t *testing.T) {
	t.Parallel()
	cases := examplePages()
	maps.Copy(cases, chordPages())
	// The message of any other example is the one of the room.
	messages := map[string]string{
		"main-clock-cant-start": "The clock can't start: the computer can't play to the mixer. Check that the mixer is on and that its USB cable is in",
		"main-clock-loop-wrong": `There is no chord "Amx". After the letter come #, b, m, 7, maj7, sus4, or dim, as in Am, F#m7, or C/E`,

		"main-mute-refused":  "Can't mute bass from here. It would silence the recording too",
		"song-player-failed": "You can't hear the layers. The Sink liken.audio.card0-pcm0p is gone. Check that the mixer is on",
	}
	examples, err := filepath.Glob("screen/testdata/page-*.json")
	if err != nil || len(examples) != len(cases) {
		t.Fatalf("there are %d examples and %d evenings, %v", len(examples), len(cases), err)
	}
	for name, evening := range cases {
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile("screen/testdata/page-" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var want picture
			if err := json.Unmarshal(body, &want); err != nil {
				t.Fatal(err)
			}
			e := evening(t)
			e.f.began = e.f.now.Add(-fromMilliseconds(want.Now))
			page, message := e.p.draw(e.f)
			if got, want := indented(t, page), indented(t, want.Page); got != want {
				t.Errorf("the page is\n%s\nwant\n%s", got, want)
			}
			if message != messages[name] {
				t.Errorf("the message is %q, want %q", message, messages[name])
			}
			if keys := e.p.keys(e.f); !slices.IsSorted(keys) {
				t.Errorf("the keys %v aren't in order", keys)
			}
		})
	}
}

func guitars1() map[string]int64 { return map[string]int64{"l1": 4} }

func aTakeOfGuitar2(t *testing.T) *evening {
	e := opened(t, withChorus("guitar")).saving().waves(guitars1())
	e.key("space")
	e.until(0)
	e.loud["guitar"] = -20
	e.until(12.6)
	return e
}

func indented(t *testing.T, value any) string {
	text, err := json.MarshalIndent(value, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// The numbers of the demo: one for each beat, and pale before the last bar.
func TestTheNumbersOfACountIn(t *testing.T) {
	t.Parallel()
	quiet := func(s *recording.SongSpec) { s.Click, s.Grid = nil, nil }
	cases := []struct {
		name string
		set  func(*recording.SongSpec)
		keys []string
		want string
	}{
		{"one bar", func(*recording.SongSpec) {}, nil, "1 2 3 4"},
		{"two bars", func(s *recording.SongSpec) { s.Click.CountInBars = 2 }, nil, "(1) (2) (3) (4) 1 2 3 4"},
		{"three beats", func(s *recording.SongSpec) { s.Click.Beats = 3 }, nil, "1 2 3"},
		{"to the second bar", func(*recording.SongSpec) {}, []string{"right"}, "1 2 3 4"},
		{"to the middle of a bar", func(s *recording.SongSpec) { s.Sections = []recording.Section{{Letter: "A", At: 172800}} }, []string{"shift+right"}, "(1) (2) (3) (4) 1 2"},
		{"no count-in", func(s *recording.SongSpec) { s.Click.CountInBars = 0 }, nil, ""},
		{"no tempo", quiet, nil, "4 3 2 1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			song := oldSong("", 47.4, "guitar")
			c.set(&song.Spec)
			e := opened(t, song).saving()
			e.key(c.keys...)
			e.key("space")
			var seen []string
			for range 200 {
				page, _ := e.p.draw(e.f)
				seen = append(seen, countText(page.Count))
				e.wait(50 * time.Millisecond)
			}
			seen = slices.DeleteFunc(slices.Compact(seen), func(text string) bool { return text == "" })
			if got := strings.Join(seen, " "); got != c.want {
				t.Errorf("the numbers are %s, want %s", got, c.want)
			}
		})
	}
}

func countText(count *picturedCount) string {
	if count == nil {
		return ""
	}
	text := digits(int64(count.Number))
	if count.Dim {
		return "(" + text + ")"
	}
	return text
}

func TestTheChartGetsWiderInATake(t *testing.T) {
	t.Parallel()
	e := newSongOpened(t)
	e.key("space")
	e.until(0)
	e.loud["guitar"] = -20
	for _, want := range []float64{60, 120, 240} {
		page, _ := e.p.draw(e.f)
		if page.Chart.To != want {
			t.Errorf("the chart ends at %v in a take of %v seconds, want %v", page.Chart.To, page.Chart.Position, want)
		}
		e.wait(time.Duration(want+1)*time.Second - time.Duration(page.Chart.Position*float64(time.Second)))
	}
}

func TestTheWordsOfTheSpaceBar(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"at the start", func(*evening) {}, "record a new layer"},
		{"at a bar", func(e *evening) { e.key("right", "right") }, "record a new layer from bar 3"},
		{"at the end", func(e *evening) { e.key("shift+right", "shift+right") }, "record a new layer from 0:47"},
		{"when somebody plays in the count-in", func(e *evening) {
			e.saving()
			e.key("space")
			e.until(-1.5)
			e.plays(time.Second, "bass")
		}, "stop"},
		{"while another session is being recorded", func(e *evening) {
			e.f.room = savedRoom{state: stateRecording, shown: &recording.Recording{}}
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar"))
			c.do(e)
			page, _ := e.p.draw(e.f)
			if got := page.Header.Action; got != c.want {
				t.Errorf("the space bar does %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheKeysThatTheKernelSends(t *testing.T) {
	t.Parallel()
	named := func(codes []uint16) string {
		var names []string
		for _, code := range codes {
			names = append(names, keyNames[code])
		}
		return strings.Join(names, " ")
	}
	cases := []struct {
		name string
		do   func(t *testing.T) *evening
		want string
	}{
		{"the live view", newEvening, "digit digit digit digit enter m / up down"},
		{"the songs", func(t *testing.T) *evening {
			e := newEvening(t)
			e.key("enter")
			return e
		}, "esc enter / up down"},
		{"a song in the list", songsOfTheWeek, "esc enter n / up down"},
		{"a take", aTakeOfGuitar2, "digit backspace s c m / up down"},
		{"a take with the help open", func(t *testing.T) *evening {
			e := aTakeOfGuitar2(t)
			e.key("/")
			return e
		}, "esc digit backspace s c m / up down"},
		{"a take that waits", func(t *testing.T) *evening {
			e := newSongOpened(t)
			e.key("space")
			return e
		}, "s c /"},
		{"a song", func(t *testing.T) *evening { return opened(t, withChorus("guitar")) }, "esc digit - = backspace r i enter s f k x c b n m / up left right down delete"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := c.do(t)
			if got := named(e.p.keys(e.f)); got != c.want {
				t.Errorf("the keys are\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// The other layers are silent from there on, so somebody wants to know why.
func TestATakeThatGoesPastTheOtherLayersSaysWhereTheyEnd(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		layers []string
		until  float64
		want   string
		quiet  bool
	}{
		{"before the end", []string{"guitar"}, 47, "vocal, take 1", false},
		{"past the end", []string{"guitar"}, 48, "your layers end at 0:47", true},
		{"no other layer", nil, 48, "vocal, take 1", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			song := withChorus(c.layers...)
			e := opened(t, song).saving()
			e.key("space")
			e.until(0)
			e.loud["vocal"] = -20
			e.until(c.until)
			page, _ := e.p.draw(e.f)
			if got := page.Header; got.Fact != c.want || got.Quiet != c.quiet {
				t.Errorf("the header is %+v, want %q", got, c.want)
			}
		})
	}
}
