package main

// The words about the keys of a song: the line at the foot, and the whole list.

import (
	"slices"
	"strings"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// songFoot has the keys that help most now. Every key has one place at the foot,
// so two keys with the same place never come together.
func (p *pages) songFoot(f facts, page *picturedPage, song *recording.Song, actions map[string]action) {
	s := p.song
	works := func(key string) bool { return actions[key] != nil }
	listens := "listen"
	if s.run != nil {
		listens = "stop"
	}
	leaves := "close"
	if p.savesRoom(f) {
		leaves = "stop saving"
	}
	click := song.Spec.Click
	switch {
	case s.playing() != nil:
		page.hint(works("backspace"), "backspace", "start over")
		page.hint(works("m"), "m", "mute")
		page.hint(works("s"), "s", "solo")
		page.hint(works("c") && s.lit != litClick, "c", "click")
	case !works("-"):
		page.hint(works("esc"), "esc", leaves)
	case s.lit == litClick:
		page.hint(works("enter"), "enter", listens)
		page.hint(true, "− =", "tempo")
		page.hint(true, "b", "tap")
		if click == nil {
			page.hint(true, "esc", leaves)
			break
		}
		if works("g") {
			page.hint(true, "g", "back to "+tempoWords(song.Spec.Grid.BeatsPerMinute))
		} else {
			page.hint(true, "r", meterWords(click))
		}
		page.hint(true, "k", "count-in: "+barsWords(click.CountInBars))
	default:
		page.hint(works("enter"), "enter", listens)
		page.hint(s.removed != nil, "delete", "bring it back")
		if lit := layerIn(song, s.lit); lit != nil {
			page.hint(works("backspace"), "backspace", "new take: "+lit.Name)
		}
		page.hint(works("left"), "← →", "move")
		if here := s.sectionHere(song); here != nil {
			_, changes := nextSectionName(here.Name)
			page.hint(here.Name != "" && changes, "f", "other name")
			page.hint(here.Name == "", "f", "name the section")
		} else {
			page.hint(works("f"), "f", "section")
		}
		page.hint(true, "esc", leaves)
	}
	page.hint(true, "/", "keys")
}

// closedActions are the actions as they are without the help, because esc only
// closes that.
func (p *pages) closedActions(f facts) map[string]action {
	closed := *p
	closed.help = false
	return closed.songActions(f)
}

// songHelp says what each key does now.
func (p *pages) songHelp(f facts, song *recording.Song) []keyWords {
	s := p.song
	_, has := song.Bars()
	step, section, leaves := "1 s", "put a section here", "close the song"
	if has {
		step, section = "a bar", "put a section at the nearest bar"
	}
	sections := []keyWords{{"f", "f", section}}
	if here := s.sectionHere(song); here != nil {
		sections = []keyWords{{"f", "f", "the next name for the section"}, {"f", "shift f", "remove the section"}}
		if _, changes := nextSectionName(here.Name); !changes {
			// A name from kubectl stays, so the key alone does nothing.
			sections = sections[1:]
		}
	}
	deletes := "delete the selected layer"
	if s.removed != nil {
		deletes = "bring the deleted layer back"
	}
	if p.savesRoom(f) {
		leaves = "stop saving the room"
	}
	again, plays := "new take of the selected layer", "listen"
	switch {
	case s.taking() && s.run.inside:
		again = "keep this take and start over"
	case s.taking():
		again = "start over"
	case s.run != nil:
		plays = "stop"
	}
	mute, solo := "mute the selected layer, or hear it", "solo the selected layer"
	switch s.lit {
	case litClick:
		mute = "mute the click, or hear it"
	case litNew:
		mute, solo = "mute its input at the mixer", "solo the new layer"
	}
	return slices.Concat([]keyWords{
		{"space", "space", p.spaceWords(song)}, {"backspace", "backspace", again}, {"enter", "enter", plays},
		{"left", "← →", "move by " + step + ", hold to go faster"}, {"left", "shift ← →", "to the section before or after"}, {"home", "home", "to the start"},
	}, sections, []keyWords{
		{"up", "↑ ↓", "select another row"}, {"c", "c", "mute the click, or hear it"},
		{"b", "b", "tap the tempo"}, {"-", "− =", "the tempo. With shift, by 10"},
		{"r", "r", "beats of a bar: 4/4, 3/4, 6/8, 2/4"}, {"k", "k", "count-in: 1 bar, 2 bars or off"}, {"g", "g", "back to the tempo of the layers"},
		{"digit", digitCaps(p.digits(f)), "mute that layer, or hear it"}, {"m", "m", mute}, {"s", "s", solo},
		{"n", "n", "name the selected layer"}, {"delete", "delete", deletes},
		{"t", "t", "its next take"}, {"x", "x", "throw its take away, or bring it back"}, {"i", "i", "its other input"}, {"esc", "esc", leaves},
	})
}

// partCaps returns the letters of the parts of a song, as the help prints them.
func partCaps(parts map[uint16]string) string {
	var letters []string
	for letter, code := range keyCodes {
		if parts[code] != "" {
			letters = append(letters, strings.ToUpper(letter))
		}
	}
	slices.Sort(letters)
	return strings.Join(letters, " ")
}
