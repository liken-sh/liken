package main

// The brackets, with one program that has patterns and with several.

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// withBass is a room whose bass has some of the drums' patterns, and one of its own.
func withBass(t *testing.T) *evening {
	e := withClock(t)
	bass := readySequencer("bass", 2, []sequencerPattern{
		{Name: "straight-eighths", Style: "rock", Beats: 4, Unit: 4}, {Name: "medium-swing", Style: "jazz", Beats: 4, Unit: 4},
		{Name: "walking", Style: "jazz", Beats: 4, Unit: 4},
	})
	bass.Spec.Pattern = "straight-eighths"
	e.f.clock.sequencers = append([]sequencer{bass}, e.f.clock.sequencers...)
	return e
}

// changes has the patterns that the keys wrote, such as "bass walking".
func (e *evening) changes() string {
	var all []string
	for _, wrote := range effectsOf[writeSequencer](e) {
		all = append(all, wrote.Name+" "+wrote.Fields["pattern"].(string))
	}
	return strings.Join(all, ", ")
}

func TestThePatternsThatChangeTogether(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		selected, changed, drums string
		keys                     []string
		want                     string
	}{
		"both have the next one":            {"", "", "straight-eighths", []string{"["}, "drums medium-swing, bass medium-swing"},
		"the next style":                    {"", "", "straight-eighths", []string{"shift+]"}, "drums medium-swing, bass medium-swing"},
		"only one has the next one":         {"", "", "straight-eighths", []string{"]"}, "drums half-time"},
		"and they meet again":               {"", "", "straight-eighths", []string{"]", "["}, "drums half-time, drums straight-eighths"},
		"the one changed last":              {"", "bass", "straight-eighths", []string{"]"}, "bass medium-swing, drums medium-swing"},
		"the style of the one changed last": {"", "bass", "straight-eighths", []string{"shift+]"}, "bass medium-swing, drums medium-swing"},
		"they play different ones":          {"", "", "half-time", []string{"]"}, "drums medium-swing"},
		"the drums play their usual one":    {"", "", "", []string{"["}, "drums medium-swing, bass medium-swing"},
		"a selected one changes alone":      {"drums", "", "straight-eighths", []string{"shift+]"}, "drums medium-swing"},
		"a selected one has no other":       {"click", "", "straight-eighths", []string{"]"}, "click every-beat"},
	} {
		t.Run(name, func(t *testing.T) {
			e := withBass(t)
			e.p.sequencer, e.p.clock.changed = c.selected, c.changed
			at := slices.IndexFunc(e.f.clock.sequencers, func(s sequencer) bool { return s.Metadata.Name == "drums" })
			e.f.clock.sequencers[at].Spec.Pattern = c.drums
			e.f.clock.sequencers[at-1].Status.Patterns = []sequencerPattern{{Name: "count-in"}, {Name: "every-beat"}}
			e.key(c.keys...)
			if got := e.changes(); got != c.want {
				t.Errorf("the keys wrote %q, want %q", got, c.want)
			}
			if e.p.sequencer != c.selected {
				t.Errorf("the key selected %q", e.p.sequencer)
			}
		})
	}
}

// Drums are on MIDI channel 10 by an old custom. Without a program there, the first
// one by its name changes.
func TestTheBracketsWithoutDrumsOnChannel10(t *testing.T) {
	t.Parallel()
	e := withBass(t)
	e.f.clock.sequencers[2].Spec.Plays.Channel = 9
	e.key("]")
	if got := e.changes(); got != "bass medium-swing, drums medium-swing" {
		t.Errorf("the key wrote %q", got)
	}
}

// Somebody selected the drums, changed them, and left the row.
func TestTheBracketsStayWithTheOneThatWasChangedLast(t *testing.T) {
	t.Parallel()
	e := withBass(t)
	e.p.sequencer = "drums"
	e.key("]")
	e.p.sequencer = ""
	e.key("]")
	if got := e.changes(); got != "drums half-time, drums medium-swing" {
		t.Errorf("the keys wrote %q", got)
	}
}

func TestTheHelpSaysWhatTheBracketsChange(t *testing.T) {
	t.Parallel()
	for selected, want := range map[string]string{"": "another pattern for drums and bass", "drums": "another pattern for drums"} {
		e := withBass(t)
		e.f.clock.sequencers[0].Status.Patterns = drumPatterns()
		e.p.sequencer = selected
		e.key("/")
		help := e.drawn().Help
		if got := help[slices.IndexFunc(help, func(h picturedHint) bool { return h.Keys == "[ ]" })].Does; got != want {
			t.Errorf("with the selection %q the help says %q", selected, got)
		}
	}
}

func TestWhatARowSaysWhenItsPatternDoesntFit(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		beats    int
		stands   bool
		selected string
		want     string
	}{
		"no pattern fits":                 {2, false, "", "has no pattern in 2/4: press R for another meter"},
		"no pattern fits a clock at rest": {2, true, "", "has no pattern in 2/4: press J, and then R for another meter"},
		"another one fits":                {3, false, "", "doesn't play in 3/4: press ] for another"},
		"the brackets are for the click":  {3, false, "click", "doesn't play in 3/4: select this row, and press ]"},
	} {
		t.Run(name, func(t *testing.T) {
			e := withClock(t)
			if !c.stands {
				e = jamming(t)
			}
			e.p.sequencer = c.selected
			e.f.clock.wanted.Beats, e.f.clock.wanted.Unit = c.beats, 4
			e.unready("drums", "MeterNotPlayed", "It plays 4/4 only")
			rows := e.drawn().Rows
			if got := rows[len(rows)-1].Note; got != c.want {
				t.Errorf("the row says %q", got)
			}
			if fits := slices.Contains(e.p.keys(e.f), keyNamed("]").code); !fits && strings.Contains(c.want, "]") {
				t.Error("] does nothing")
			}
		})
	}
}

// The status is behind the key for a moment.
func TestARowWhoseNewPatternFitsHasNoFault(t *testing.T) {
	t.Parallel()
	e := jamming(t)
	e.f.clock.wanted.Beats, e.f.clock.wanted.Unit = 3, 4
	e.unready("drums", "MeterNotPlayed", "It plays 4/4 only")
	e.key("]")
	rows := e.drawn().Rows
	if last := rows[len(rows)-1]; last.Note != "starting" || !last.Dim {
		t.Errorf("the row is %+v", last)
	}
	e.wait(time.Second)
}

// Somebody changed the meter while the clock stands. The programs hear of it at the next
// start, so nothing is wrong with a pattern that fits, and nothing starts.
func TestARowSaysNothingWhileTheNewMeterWaitsForTheClock(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.unready("drums", "MeterNotPlayed", "The pattern is in 4/4 and the clock in 3/4")
	rows := e.drawn().Rows
	if last := rows[len(rows)-1]; last.Note != "" || last.Dim {
		t.Errorf("the row is %+v", last)
	}
}

// Somebody dropped in some MIDI files and pressed J. The first one in 4/4 plays.
func TestAPlayerOfFilesShowsWhatPlaysBeforeAChoice(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	song := readySequencer("song", 5, []sequencerPattern{
		{Name: "minuet-in-g", Style: "classical", Beats: 3, Unit: 4}, {Name: "ode-to-joy", Style: "classical", Beats: 4, Unit: 4}, {Name: "riff", Beats: 4, Unit: 4},
	})
	song.Spec.Files = &struct{}{}
	e.f.clock.sequencers = append(e.f.clock.sequencers, song)
	says := func(want string) {
		t.Helper()
		rows := e.drawn().Rows
		if got := strings.Join(rows[len(rows)-1].Print, ", "); got != want {
			t.Errorf("the row says %q, want %q", got, want)
		}
	}
	// While the clock stands, midi-operator doesn't know the meter of the next start.
	e.f.clock.wanted.Beats, e.f.clock.wanted.Unit = 3, 4
	says("classical · minuet in g")
	e.f.clock.wanted.Beats, e.f.clock.wanted.Unit = 7, 8
	says("")
	e.f.clock.wanted.Beats, e.f.clock.wanted.Unit = 4, 4
	says("classical · ode to joy")
	e.p.sequencer = "song"
	e.key("]")
	if got := e.changes(); got != "song riff" {
		t.Errorf("] wrote %q, want the file after the one that plays", got)
	}
}

func TestMOnARowThatVanishedDoesNothing(t *testing.T) {
	t.Parallel()
	e := withClock(t)
	e.p.sequencer = "drums"
	e.f.clock.sequencers = e.f.clock.sequencers[:1]
	e.key("m")
	if got := effectsOf[muteInputs](e); len(got) != 0 {
		t.Errorf("M for the drums muted %v", got)
	}
}
