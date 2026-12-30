package main

// The order of the rows of the live view, and the digit of each one.

import (
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// withBand is a room whose drums, bass, and click play a sound module. A second
// synthesizer is below it, and a pad plays an instrument that the Studio doesn't have.
func withBand(t *testing.T) *evening {
	e := withSoundModule(withBass(t))
	organ := inputRow{name: "organ", tracks: []inputTrack{{name: "organ", number: 15, mixer: "desk", input: "15", muted: new(false), tap: studio.Capture{Tap: "PRE"}}}}
	e.f.inputs = append(e.f.inputs, organ)
	e.f.clock.returns = append(e.f.clock.returns, synthesizerSound{"organ", []string{"organ"}})
	bass, click, drums := e.f.clock.sequencers[0], e.f.clock.sequencers[1], e.f.clock.sequencers[2]
	lead, pad := readySequencer("lead", 1, nil), readySequencer("pad", 3, nil)
	lead.Spec.Plays.Synthesizer, pad.Spec.Plays.Synthesizer = "organ", "strings"
	e.f.clock.sequencers = []sequencer{lead, pad, drums, bass, click}
	return e.reopened()
}

// reopened is the page as somebody finds it who opens it now.
func (e *evening) reopened() *evening {
	e.p.numbers = rowNumbers{}
	return e
}

// rowsShown has the digit and the name of each row, with > before one that is below the
// sound that it plays.
func rowsShown(page *picturedPage) string {
	var rows []string
	for _, row := range page.Rows {
		words := strings.TrimSpace(row.Cap + " " + row.Name)
		if len(row.PlaysInto) > 0 {
			words = "> " + words
		}
		rows = append(rows, words)
	}
	return strings.Join(rows, ", ")
}

func TestASequencerIsBelowTheSoundThatItPlays(t *testing.T) {
	t.Parallel()
	want := "1 guitar, 2 bass, 3 overhead, 4 vocal, 5 sound-module, > 6 drums, > 7 bass, > 8 click, 9 organ, > 0 lead, ⇧1 pad"
	if got := rowsShown(withBand(t).drawn()); got != want {
		t.Errorf("the rows are\n%s\nwant\n%s", got, want)
	}
}

func TestASequencerSaysWhereItsSoundIs(t *testing.T) {
	t.Parallel()
	rows := withBand(t).drawn().Rows
	drums, pad := rows[5], rows[len(rows)-1]
	if !slices.Equal(drums.PlaysInto, []string{"sound-left", "sound-right"}) || drums.Channel != 10 {
		t.Errorf("the drums are on channel %d of %q", drums.Channel, drums.PlaysInto)
	}
	if pad.PlaysInto != nil || pad.Channel != 3 {
		t.Errorf("the Sequencer of an unknown instrument is on channel %d of %q", pad.Channel, pad.PlaysInto)
	}
}

// Without spec.layers, the page has no rows of the inputs. The screen draws them all the
// same.
func TestASequencerNamesItsSoundWithoutTheRowOfIt(t *testing.T) {
	t.Parallel()
	e := withBand(t)
	e.f.inputs = nil
	if got, want := rowsShown(e.drawn()), "> 1 drums, > 2 bass, > 3 click, > 4 lead, 5 pad"; got != want {
		t.Errorf("the rows are\n%s\nwant\n%s", got, want)
	}
}

func TestTheArrowsGoFromRowToRow(t *testing.T) {
	t.Parallel()
	e := withBand(t)
	var lit []string
	for range len(e.drawn().Rows) {
		rows := e.drawn().Rows
		lit = append(lit, rows[slices.IndexFunc(rows, func(r picturedRow) bool { return r.Lit })].Name)
		e.key("down")
	}
	if got, want := strings.Join(lit, ", "), "guitar, bass, overhead, vocal, sound-module, drums, bass, click, organ, lead, pad"; got != want {
		t.Errorf("the arrow went to\n%s\nwant\n%s", got, want)
	}
}

// A Studio can have an instrument and an input with one name.
func TestTwoInputsWithOneName(t *testing.T) {
	t.Parallel()
	e := newEvening(t)
	synth := inputRow{name: "guitar", tracks: []inputTrack{{name: "guitar-synth", number: 13, mixer: "desk", input: "13", muted: new(false), tap: studio.Capture{Tap: "PRE"}}}}
	e.f.inputs = append(e.f.inputs, synth)
	e.reopened()
	if got, want := rowsShown(e.drawn()), "1 guitar, 2 bass, 3 overhead, 4 vocal, 5 guitar"; got != want {
		t.Errorf("the rows are\n%s\nwant\n%s", got, want)
	}
	e.key("down", "down", "down", "down")
	rows := e.drawn().Rows
	if litRows(rows) != 1 || !rows[4].Lit {
		t.Errorf("after the arrows the page has %+v", rows)
	}
	e.key("m", "1", "5")
	var got []string
	for _, each := range effectsOf[muteInputs](e) {
		got = append(got, strings.Join(each.Inputs, " "))
	}
	if strings.Join(got, ", ") != "13, 9, 13" {
		t.Errorf("M in the last row, 1, and 5 muted %q", got)
	}
}

func TestTheOrderOfTheSequencers(t *testing.T) {
	t.Parallel()
	all := []sequencer{readySequencer("bass", 2, nil), readySequencer("click", 10, nil), readySequencer("drums", 10, nil), readySequencer("pad", 3, nil)}
	for name, c := range map[string]struct {
		order []string
		want  string
	}{
		"nothing chosen":          {nil, "bass click drums pad"},
		"all of them":             {[]string{"drums", "bass", "click", "pad"}, "drums bass click pad"},
		"the others by name":      {[]string{"drums"}, "drums bass click pad"},
		"a name that isn't there": {[]string{"strings", "pad", "drums"}, "pad drums bass click"},
		"a name twice":            {[]string{"drums", "bass", "drums"}, "drums bass click pad"},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, each := range inOrder(followersOf("desk", "music", all), c.order) {
				got = append(got, each.Metadata.Name)
			}
			if strings.Join(got, " ") != c.want {
				t.Errorf("the order is %v, want %s", got, c.want)
			}
		})
	}
}

// Somebody has the digits in mind while the page is open.
func TestADigitStaysWithItsRow(t *testing.T) {
	t.Parallel()
	const usual = "1 guitar, 2 bass, 3 overhead, 4 vocal, 5 sound-module, > 6 bass, > 7 click, > 8 drums"
	turned := func(e *evening) {
		e.f.clock.sequencers = inOrder(e.f.clock.sequencers, []string{"drums", "bass"})
	}
	const kept = "1 guitar, 2 bass, 3 overhead, 4 vocal, 5 sound-module, > 8 drums, > 6 bass, > 7 click"
	const anew = "1 guitar, 2 bass, 3 overhead, 4 vocal, 5 sound-module, > 6 drums, > 7 bass, > 8 click"
	gone := func(e *evening) { e.f.clock.sequencers = slices.Clone(e.f.clock.sequencers)[1:] }
	for name, c := range map[string]struct {
		do   func(e *evening)
		want string
	}{
		"nothing changes":     {func(*evening) {}, usual},
		"another order":       {turned, kept},
		"a Sequencer is gone": {gone, "1 guitar, 2 bass, 3 overhead, 4 vocal, 5 sound-module, > 7 click, > 8 drums"},
		"a new Sequencer": {func(e *evening) {
			e.f.clock.sequencers = append([]sequencer{readySequencer("arp", 1, nil)}, e.f.clock.sequencers...)
		}, "1 guitar, 2 bass, 3 overhead, 4 vocal, 5 sound-module, > 9 arp, > 6 bass, > 7 click, > 8 drums"},
		"an input without its mixer": {func(e *evening) {
			e.f.inputs = slices.Clone(e.f.inputs)
			e.f.inputs[0].tracks = []inputTrack{{name: "guitar", number: 9}}
		}, "guitar, 2 bass, 3 overhead, 4 vocal, 5 sound-module, > 6 bass, > 7 click, > 8 drums"},
		"the songs in between": {func(e *evening) {
			turned(e)
			e.key("enter")
			e.wait(second)
			e.key("esc")
		}, anew},
		"a dark screen in between": {func(e *evening) {
			turned(e)
			e.f.dark = true
			e.wait(second)
			e.f.dark = false
		}, anew},
		"a page without rows in between": {func(e *evening) {
			turned(e)
			e.f.room.blocked = true
			e.wait(second)
			e.f.room.blocked = false
		}, anew},
		"an interface that is away during a session": {func(e *evening) {
			turned(e)
			e.f.room.shown, e.f.room.blocked = &recording.Recording{}, true
		}, kept},
	} {
		t.Run(name, func(t *testing.T) {
			e := withSoundModule(withBass(t))
			e.wait(rowsSettle + second)
			c.do(e)
			e.wait(second)
			if got := rowsShown(e.drawn()); got != c.want {
				t.Errorf("the rows are\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// The watches of a program that just began come one after the other.
func TestTheRowsThatArriveFirstDontTakeTheDigitsOfTheOthers(t *testing.T) {
	t.Parallel()
	e := withClock(t).reopened()
	inputs := e.f.inputs
	e.f.inputs = nil
	e.wait(2 * second)
	e.f.inputs = inputs
	e.wait(rowsSettle + second)
	if got, want := rowsShown(e.drawn()), "1 guitar, 2 bass, 3 overhead, 4 vocal, 5 click, 6 drums"; got != want {
		t.Errorf("the rows are %s, want %s", got, want)
	}
}

func TestADigitMutesTheRowThatHasIt(t *testing.T) {
	t.Parallel()
	e := withSoundModule(withBass(t))
	e.wait(rowsSettle + second)
	e.f.clock.sequencers = inOrder(e.f.clock.sequencers, []string{"drums"})
	e.key("8", "6")
	var got []string
	for _, each := range effectsOf[writeSequencer](e) {
		got = append(got, each.Name)
	}
	if strings.Join(got, " ") != "drums bass" {
		t.Errorf("8 and 6 muted %v", got)
	}
}

func TestAStandingClockHasItsTempoOnThePage(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	if page := e.drawn(); page.Tempo != "100 bpm · 4/4" || page.Clock != nil {
		t.Errorf("before the start the page has %q and %+v", page.Tempo, page.Clock)
	}
	e.key("j")
	if page := e.drawn(); page.Tempo != "" || page.Clock == nil {
		t.Errorf("after the start the page has %q and %+v", page.Tempo, page.Clock)
	}
	if page := newEvening(t).drawn(); page.Tempo != "" {
		t.Errorf("without a clock the page has %q", page.Tempo)
	}
}

func TestAHintHasThePadThatDoesTheSame(t *testing.T) {
	t.Parallel()
	pads := func(page *picturedPage) string {
		words := []string{"space " + page.Pad}
		for _, hint := range page.Foot {
			if hint.Pad != "" {
				words = append(words, hint.Keys+" "+hint.Pad)
			}
		}
		return strings.Join(words, ", ")
	}
	at := func(do ...string) func(t *testing.T) *evening {
		return func(t *testing.T) *evening {
			e := withClock(t)
			padded(e.f.recorder)
			e.key(do...)
			return e
		}
	}
	lost := at()
	for name, c := range map[string]struct {
		room func(t *testing.T) *evening
		want string
	}{
		"the clock stands":   {at(), "space pad 5, enter pad 6, l pad 7, [ ] ] pad 4, j pad 8"},
		"a bar of the loop":  {at("right", "a", "enter", "right"), "space pad 5, backspace pad 7, ← → pads 1, 2"},
		"a taught loop":      {at("l"), "space pad 5, enter pad 6, l pad 7, ← → pads 1, 2"},
		"a new song":         {at("enter", "enter"), "space pad 5, enter pad 6, b pad 3"},
		"no pads":            {withClock, "space "},
		"the pads are away":  {func(t *testing.T) *evening { e := lost(t); e.f.padsLost = true; return e }, "space "},
		"somebody types":     {func(t *testing.T) *evening { e := namingGuitar2(t); padded(e.f.recorder); return e }, "space "},
		"a song with layers": {func(t *testing.T) *evening { e := opened(t, withChorus("guitar")); padded(e.f.recorder); return e }, "space pad 5, enter pad 6, backspace pad 7, ← → pads 1, 2"},
		"two pads for one of the brackets": {func(t *testing.T) *evening {
			e := withClock(t)
			padded(e.f.recorder)
			e.f.recorder.Spec.Pads.Keys = []recording.PadKey{{Note: 40, Key: "]", Label: "5"}, {Note: 41, Key: "]"}}
			return e
		}, "space , [ ] ] pad 5 or note 41"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := pads(c.room(t).drawn()); got != c.want {
				t.Errorf("the pads are\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}
