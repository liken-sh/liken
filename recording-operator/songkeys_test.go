package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// sections says where the sections of the open song are.
func (e *evening) sections() string {
	var sections []string
	for _, stop := range stopsOf(e.p.song.view()) {
		sections = append(sections, fmt.Sprintf("%s %.1f", stop.label, float64(stop.at)/songRate))
	}
	return strings.Join(sections, ", ") + fmt.Sprintf(" at %.1f", float64(e.p.song.place)/songRate)
}

// Bars are 2.4 seconds, and the song ends after 47.4.
func TestTheKeysOfThePlace(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"three bars on and one back", func(e *evening) { e.key("right", "right", "right", "left") }, "start 0.0, chorus 24.0, 0:47 47.4 at 4.8"},
		{"before the start", func(e *evening) { e.key("left") }, "start 0.0, chorus 24.0, 0:47 47.4 at 0.0"},
		{"to the section and to the end", func(e *evening) { e.key("shift+right", "shift+right", "shift+right") }, "start 0.0, chorus 24.0, 0:47 47.4 at 47.4"},
		{"back to the section", func(e *evening) { e.key("shift+right", "shift+right", "shift+left") }, "start 0.0, chorus 24.0, 0:47 47.4 at 24.0"},
		{"home", func(e *evening) { e.key("shift+right", "home") }, "start 0.0, chorus 24.0, 0:47 47.4 at 0.0"},
		{"a section, and away again", func(e *evening) { e.key("right", "f", "shift+f") }, "start 0.0, chorus 24.0, 0:47 47.4 at 2.4"},
		{"a section and its names", func(e *evening) { e.key("right", "f", "f", "f", "f") }, "start 0.0, bridge 2.4, chorus 24.0, 0:47 47.4 at 2.4"},
		{"the name after the solo", func(e *evening) { e.key("right", "f", "f", "f", "f", "f", "f") }, "start 0.0, intro 2.4, chorus 24.0, 0:47 47.4 at 2.4"},
		{"a section without a name again", func(e *evening) { e.key("right", "f", "f", "f", "f", "f", "f", "f", "f") }, "start 0.0, B 2.4, chorus 24.0, 0:47 47.4 at 2.4"},
		{"a name from kubectl", func(e *evening) {
			e.p.song.base.Spec.Sections[0].Name = "verse 2"
			e.f.songs[0] = e.p.song.base
			e.key("shift+right", "f", "f")
		}, "start 0.0, verse 2 24.0, 0:47 47.4 at 24.0"},
		{"a removal without a section", func(e *evening) { e.key("right", "shift+f") }, "start 0.0, chorus 24.0, 0:47 47.4 at 2.4"},
		{"a letter does not come back while the song is open", func(e *evening) { e.key("right", "f", "shift+f", "right", "f") }, "start 0.0, C 4.8, chorus 24.0, 0:47 47.4 at 4.8"},
		{"a section at the start", func(e *evening) { e.key("f") }, "B 0.0, chorus 24.0, 0:47 47.4 at 0.0"},
		{"a section while it plays", func(e *evening) {
			e.key("enter")
			e.until(4.9)
			e.key("f", "enter")
		}, "start 0.0, B 4.8, chorus 24.0, 0:47 47.4 at 4.8"},
		{"a removal while it plays", func(e *evening) {
			e.key("shift+right", "enter")
			e.until(24.1)
			e.key("shift+f", "enter")
		}, "start 0.0, chorus 24.0, 0:47 47.4 at 24.0"},
		{"a section beside another one", func(e *evening) {
			e.key("enter")
			e.until(24.2)
			e.key("f", "enter")
		}, "start 0.0, chorus 24.0, 0:47 47.4 at 24.0"},
		{"an arrow while it plays", func(e *evening) {
			e.key("enter")
			e.until(5)
			e.key("right", "right")
		}, "start 0.0, chorus 24.0, 0:47 47.4 at 9.6"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar"))
			c.do(e)
			if got := e.sections(); got != c.want {
				t.Errorf("the places are\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

func TestAnArrowJumpsInTheRunThatPlays(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar"))
	e.key("enter")
	e.until(5)
	e.key("right")
	commands := effectsOf[playerCommand](e)
	if len(commands) != 2 || commands[1].Do != playJump || commands[1].Run != commands[0].Run || *commands[1].From != 7.2*songRate {
		t.Errorf("the commands are %+v, want a jump to the next bar", commands)
	}
}

func TestAHeldArrowGetsFaster(t *testing.T) {
	t.Parallel()
	e := opened(t, oldSong("", 400, "guitar"))
	e.key("right")
	steps := []int64{}
	for range 4 {
		before := e.p.song.place
		for range 33 {
			e.f.now = e.f.now.Add(30 * time.Millisecond)
			k := keyNamed("right")
			k.repeat, k.page = true, e.p.id()
			e.carry(e.p.press(e.f, k))
		}
		steps = append(steps, (e.p.song.place-before)/115200)
	}
	if !slices.IsSorted(steps) || steps[0] < 3 || steps[3] > 18 || steps[3] <= steps[0] {
		t.Errorf("the bars in each second are %v, want a few and then more", steps)
	}
}

func TestTheKeysOfTheClick(t *testing.T) {
	t.Parallel()
	quiet := func(e *evening) {
		e.p.song.base.Spec.Click, e.p.song.base.Spec.Grid = nil, nil
		e.f.songs[0] = e.p.song.base
	}
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"slower and faster", func(e *evening) { e.key("-", "-", "=") }, "99 bpm, recorded at 100"},
		{"by ten", func(e *evening) { e.key("shift+=", "shift+=") }, "120 bpm, recorded at 100"},
		{"as slow as it gets", func(e *evening) { e.key("shift+-", "shift+-", "shift+-", "shift+-", "shift+-", "shift+-", "shift+-") }, "40 bpm, recorded at 100"},
		{"as fast as it gets", func(e *evening) { e.key(slices.Repeat([]string{"shift+="}, 20)...) }, "240 bpm, recorded at 100"},
		{"as fast as it gets in eighths", func(e *evening) { e.key(append([]string{"r", "r"}, slices.Repeat([]string{"shift+="}, 40)...)...) }, "480 bpm, recorded at 100"},
		{"back to the layers", func(e *evening) { e.key("-", "g") }, "100 bpm, 4/4"},
		{"back to layers with a fraction", func(e *evening) {
			e.p.song.base.Spec.Grid.BeatsPerMinute, e.f.songs[0] = 72.5, e.p.song.base
			e.key("g")
		}, "72.5 bpm, 4/4"},
		{"the beats of a bar", func(e *evening) { e.key("r", "r") }, "100 bpm, 6/8"},
		{"all the beats of a bar", func(e *evening) { e.key("r", "r", "r", "r") }, "100 bpm, 4/4"},
		{"one tap", func(e *evening) { e.key("b") }, "tap again"},
		{"four taps", func(e *evening) {
			for range 4 {
				e.key("b")
				e.wait(500 * time.Millisecond)
			}
		}, "120 bpm, recorded at 100"},
		{"a tap long after another", func(e *evening) {
			e.key("b")
			e.wait(3 * time.Second)
			e.key("b")
			e.wait(3 * time.Second)
		}, "100 bpm, 4/4"},
		{"no tempo", quiet, "no tempo"},
		{"a first tempo", func(e *evening) {
			quiet(e)
			e.key("=")
		}, "100 bpm, 4/4"},
		{"the click of a song without a tempo", func(e *evening) {
			quiet(e)
			e.key("c")
		}, "no tempo"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar"))
			c.do(e)
			page, _ := e.p.draw(e.f)
			if got := strings.Join(page.Rows[0].Print, ", "); got != c.want {
				t.Errorf("the click has %s, want %s", got, c.want)
			}
		})
	}
}

func TestTheKeyOfTheCountIn(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar"))
	e.key("k")
	if got := e.song().Spec.Click.CountInBars; got != 2 || e.p.note != "count-in: 2 bars" {
		t.Errorf("the count-in is %d with the note %q, want 2 bars", got, e.p.note)
	}
	e.key("k")
	if got := e.song().Spec.Click.CountInBars; got != 0 {
		t.Errorf("the count-in is %d, want none", got)
	}
}

func TestTheKeysOfATake(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"the next take", func(e *evening) { e.key("t") }, "stopped at 0.0 | bass *1:0.0–47.4 | >guitar *1:0.0–47.4 2:0.0–20.0 3:0.0–30.0"},
		{"round and round", func(e *evening) { e.key("t", "t", "t") }, "stopped at 0.0 | bass *1:0.0–47.4 | >guitar 1:0.0–47.4 2:0.0–20.0 *3:0.0–30.0"},
		{"thrown away", func(e *evening) { e.key("x") }, "stopped at 0.0 | bass *1:0.0–47.4 | >guitar 1:0.0–47.4 *2:0.0–20.0 3:0.0–30.0x"},
		{"and brought back", func(e *evening) { e.key("x", "x") }, "stopped at 0.0 | bass *1:0.0–47.4 | >guitar 1:0.0–47.4 2:0.0–20.0 *3:0.0–30.0"},
		{"the only take thrown away", func(e *evening) { e.key("up", "x") }, "stopped at 0.0 | >bass *1:0.0–47.4x | guitar 1:0.0–47.4 2:0.0–20.0 *3:0.0–30.0"},
		{"and a new layer, and brought back", func(e *evening) {
			e.key("up", "x")
			e.takeOf(2*time.Second, "vocal")
			e.key("up", "up", "x")
		}, "stopped at 0.0 | >bass *1:0.0–47.4 | guitar 1:0.0–47.4 2:0.0–20.0 *3:0.0–30.0 | vocal *1:0.0–2.1"},
		{"a mute and a solo", func(e *evening) { e.key("1", "s", "m") }, "stopped at 0.0 | bass *1:0.0–47.4 muted | >guitar 1:0.0–47.4 2:0.0–20.0 *3:0.0–30.0 muted solo"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			song := withChorus("bass", "guitar")
			song.Spec.Takes = append(song.Spec.Takes, oldTake("t3", "l2", 2, 20, "guitar"), oldTake("t4", "l2", 3, 30, "guitar"))
			song.Spec.Layers[1].Take = "t4"
			e := opened(t, song)
			c.do(e)
			if got := e.log(); got != c.want {
				t.Errorf("the song is\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

func TestWhoIsHeard(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		do   func(e *evening)
		want string
	}{
		{"everybody", func(*evening) {}, "l1:1 l2:1"},
		{"a mute", func(e *evening) { e.key("1") }, "l1:0 l2:1"},
		{"a solo wins over a mute", func(e *evening) { e.key("m", "s") }, "l1:0 l2:1"},
		{"a new take joins a solo", func(e *evening) {
			e.key("s")
			e.takeOf(2*time.Second, "vocal")
		}, "l1:0 l2:1 l3:1"},
		{"and leaves it", func(e *evening) {
			e.key("s")
			e.takeOf(2*time.Second, "vocal")
			e.key("s")
		}, "l1:0 l2:1 l3:0"},
		{"the solo is over", func(e *evening) {
			e.key("s")
			e.takeOf(2*time.Second, "vocal")
			e.key("up", "s")
		}, "l1:1 l2:1 l3:1"},
		{"another solo after that", func(e *evening) {
			e.key("s")
			e.takeOf(2*time.Second, "vocal")
			e.key("up", "s", "up", "s")
		}, "l1:1 l2:0 l3:0"},
		{"a new take of the layer with the solo", func(e *evening) {
			e.key("s", "backspace")
			e.until(1)
		}, "l1:1 l2:1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar", "bass"))
			c.do(e)
			var got []string
			for _, layer := range e.load.Layers {
				got = append(got, fmt.Sprintf("%s:%.0f", layer.ID, e.mix.Layers[layer.ID]))
			}
			if text := strings.Join(got, " "); text != c.want {
				t.Errorf("the mix is %s, want %s", text, c.want)
			}
		})
	}
}

func TestTheOtherInputOfATake(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		vocal float64
		keys  []string
		want  []string
		named string
	}{
		{"as it was heard", -34, nil, []string{"guitar"}, "guitar"},
		{"the one that also sounded", -34, []string{"i"}, []string{"vocal"}, "vocal"},
		{"both", -34, []string{"i", "i"}, []string{"guitar", "vocal"}, "guitar + vocal"},
		{"one that nobody heard", -34, []string{"i", "i", "i"}, []string{"bass"}, "bass"},
		{"and round again", -34, []string{"i", "i", "i", "i", "i"}, []string{"guitar"}, "guitar"},
		{"somebody who sings and plays", -28, nil, []string{"guitar", "vocal"}, "guitar + vocal"},
		{"the first one alone", -28, []string{"i"}, []string{"guitar"}, "guitar"},
		{"the other one alone", -28, []string{"i", "i"}, []string{"vocal"}, "vocal"},
		{"one of the others", -28, []string{"i", "i", "i"}, []string{"bass"}, "bass"},
		{"and round to both", -28, []string{"i", "i", "i", "i", "i"}, []string{"guitar", "vocal"}, "guitar + vocal"},
		{"a voice that is louder than the guitar", -14, nil, []string{"guitar", "vocal"}, "guitar + vocal"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newSongOpened(t)
			e.key("space")
			e.until(0)
			e.loud["vocal"] = c.vocal
			e.loud["guitar"] = -20
			e.wait(3 * time.Second)
			e.key("space")
			e.key(c.keys...)
			song := e.song()
			if got := song.Spec.Takes[0].Inputs; !slices.Equal(got, c.want) || song.Spec.Layers[0].Name != c.named {
				t.Errorf("the layer %s has the inputs %v, want %s with %v", song.Spec.Layers[0].Name, got, c.named, c.want)
			}
		})
	}
}

// A new take has what somebody played this time. When a key said which inputs the
// layer has, it has those.
func TestSomebodySingsAlongInTheNextTake(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		keys []string
		want []string
	}{
		{"the first take was the guitar", nil, []string{"guitar", "vocal"}},
		{"somebody chose the guitar", []string{"i", "i", "i", "i"}, []string{"guitar"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := opened(t, withChorus("guitar"))
			e.key(c.keys...)
			e.key("backspace")
			e.until(0)
			e.loud["guitar"], e.loud["vocal"] = -20, -24
			e.wait(3 * time.Second)
			e.key("space")
			song := e.song()
			if got := song.Take(song.Spec.Layers[0].Take); got.Number != 2 || !slices.Equal(got.Inputs, c.want) {
				t.Errorf("the take is %+v, want the inputs %v", got, c.want)
			}
		})
	}
}

// Two inputs are both in the middle, and the page names them in every place.
func TestATakeOfSomebodyWhoSingsAndPlays(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("bass")).saving()
	e.key("space")
	e.until(0)
	e.loud["guitar"] = -20
	e.wait(3 * time.Second)
	e.loud["vocal"] = -18
	e.wait(4 * time.Second)
	page, _ := e.p.draw(e.f)
	row := page.Rows[2]
	if page.Header.Fact != "guitar + vocal, take 1" || row.Name != "guitar + vocal" || row.Print[0] != "in 9·11" || !slices.Equal(row.Tracks, []string{"guitar", "vocal"}) {
		t.Errorf("the page says %q, with the row %+v", page.Header.Fact, row)
	}
	// A program that dies now leaves a take with both.
	if song := e.song(); !slices.Equal(song.Spec.Takes[1].Inputs, []string{"guitar", "vocal"}) {
		t.Errorf("the take has %v before its end", song.Spec.Takes[1].Inputs)
	}
	e.key("space")
	page, _ = e.p.draw(e.f)
	if row := page.Rows[2]; row.Name != "guitar + vocal" || row.Print[0] != "in 9·11" {
		t.Errorf("the row is %+v after the take", row)
	}
	want := []playerTrack{{Name: "guitar", Left: 1, Right: 1}, {Name: "vocal", Left: 1, Right: 1}}
	if got := e.load.Layers[1].Pieces[0].Tracks; !slices.Equal(got, want) {
		t.Errorf("the player has %+v, want both in the middle", got)
	}
}

// The input stays wrong in one half otherwise.
func TestTheOtherInputIsForBothHalvesOfABrokenTake(t *testing.T) {
	t.Parallel()
	song := withChorus("guitar")
	song.Spec.Takes = append(song.Spec.Takes, oldTake("t2", "l1", 2, 20, "guitar"))
	song.Spec.Takes[1].Over, song.Spec.Layers[0].Take = "t1", "t2"
	e := opened(t, song)
	e.p.song.halves["t2"] = []string{"t1", "t2"}
	e.key("i")
	for _, take := range e.song().Spec.Takes {
		if slices.Contains(take.Inputs, "guitar") {
			t.Errorf("the take %s still has %v", take.ID, take.Inputs)
		}
	}
}

func TestANameThatSomebodyChoseStays(t *testing.T) {
	t.Parallel()
	song := withChorus("guitar")
	song.Spec.Layers[0].Name = "the riff"
	e := opened(t, song)
	e.key("i")
	if got := e.song().Spec.Layers[0].Name; got != "the riff" {
		t.Errorf("the layer is %s, want its own name", got)
	}
}

func TestTheKeysOfTheNewLayerInATake(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar")).saving()
	e.key("space")
	e.until(0)
	e.loud["vocal"] = -20
	e.wait(time.Second)
	e.key("m", "s")
	page, _ := e.p.draw(e.f)
	if row := page.Rows[2]; !row.Muted || !row.Soloed || !e.f.inputs[3].muted() {
		t.Errorf("the row is %+v, want the mute of the mixer and a solo", row)
	}
	e.key("space")
	if layer := e.song().Spec.Layers[1]; layer.Muted || !layer.Soloed {
		t.Errorf("the layer is %+v, want a solo and no mute", layer)
	}
}

func TestEscLeavesInSteps(t *testing.T) {
	t.Parallel()
	e := guitarThen(t)
	e.key("esc")
	if stops := effectsOf[stopRecording](e); len(stops) != 1 || stops[0].UID != "uid-of-desk-2026-12-21-200102" || e.p.song == nil {
		t.Fatalf("the ends are %+v, want the one of the room, and the song still open", stops)
	}
	e.key("/", "esc")
	if e.p.song == nil {
		t.Fatal("esc closed the song and not the help")
	}
	e.key("esc")
	if e.p.id() != pageMain {
		t.Errorf("the page is %s, want the main page", e.p.id())
	}
}

func TestARecordingForASongThatIsClosedEnds(t *testing.T) {
	t.Parallel()
	e := newSongOpened(t)
	e.key("space")
	room := e.f.room
	e.f.room = savedRoom{state: stateReady}
	e.wait(time.Second)
	e.key("space", "esc")
	e.f.room = room
	e.wait(time.Second)
	if stops := effectsOf[stopRecording](e); len(stops) != 1 || e.p.id() != pageMain {
		t.Errorf("the ends are %+v on the page %s, want one, and the main page", stops, e.p.id())
	}
}

func TestAKeyBelongsToThePageThatSomebodySaw(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	k := keyNamed("enter")
	k.page = e.p.id()
	e.key("enter")
	e.carry(e.p.press(e.f, k))
	if e.p.id() != pageSongs {
		t.Errorf("the page is %s, want the songs", e.p.id())
	}
}

func TestSpaceOnTheSongsRecordsALayer(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	e.f.songs = []recording.Song{withChorus("guitar")}
	e.key("enter", "space")
	e.until(0)
	if got := e.p.id(); got != "song harbor" || !e.p.song.taking() {
		t.Errorf("the page is %s, want a take of the song", got)
	}
}

func TestNoSongDuringASession(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	e.f.room = savedRoom{state: stateRecording, shown: &recording.Recording{}}
	e.key("enter")
	if e.p.id() != pageMain {
		t.Errorf("the page is %s, want the main page", e.p.id())
	}
}

func TestTheLettersOfTheSections(t *testing.T) {
	t.Parallel()
	for number, want := range map[int]string{1: "A", 26: "Z", 27: "AA", 52: "AZ", 53: "BA"} {
		song := recording.Song{Spec: recording.SongSpec{Sections: []recording.Section{{Letter: want}}}}
		if got := sectionLetter(number); got != want || highestLetter(&song) != number {
			t.Errorf("the section %d is %s, and %s is %d", number, got, want, highestLetter(&song))
		}
	}
}
