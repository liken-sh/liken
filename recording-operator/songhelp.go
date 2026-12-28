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
		if lit := layerIn(song, s.lit); lit != nil {
			page.hint(works("backspace"), "backspace", "new take: "+lit.Name)
		}
		page.hint(works("left"), "← →", "move")
		if here := flagAt(song, s.place); here != nil && s.run == nil {
			page.hint(here.Name != "", "n", "other name")
			page.hint(here.Name == "", "n", "name the flag")
		} else {
			page.hint(works("f"), "f", "flag")
		}
		page.hint(true, "esc", leaves)
	}
	page.hint(true, "/", "keys")
}

func (p *pages) songHelp(f facts, song *recording.Song) []picturedHint {
	s := p.song
	sound := []picturedHint{}
	if rows := p.digits(f); len(rows) > 0 {
		sound = append(sound, picturedHint{digitCaps(rows), "mute that layer, or hear it"})
	}
	sound = append(sound, picturedHint{"m", "mute the lit layer"}, picturedHint{"s", "solo the lit layer"})
	click := picturedHint{"c", "mute the click, or hear it"}
	light := picturedHint{"↑ ↓", "light another row"}
	if s.playing() != nil {
		return append([]picturedHint{{"space", "stop"}, {"backspace", "keep this take and start over"}, light, click}, sound...)
	}
	_, has := song.Bars()
	step, flag, leaves := "1 s", "put a flag here, or remove it", "close the song"
	if has {
		step, flag = "a bar", "a flag at the nearest bar, or remove it"
	}
	if p.savesRoom(f) {
		leaves = "stop saving the room"
	}
	return slices.Concat([]picturedHint{
		{"space", "record a new layer"}, {"backspace", "new take of the lit layer"}, {"enter", "listen, or stop"},
		{"← →", "move by " + step + ", hold to go faster"}, {"shift ← →", "to the flag before or after"}, {"home", "to the start"},
		{"f", flag}, {"n", "the next name for the flag"}, light, click, {"b", "tap the tempo"}, {"− =", "the tempo. With shift, by 10"},
		{"r", "beats of a bar: 4/4, 3/4, 6/8, 2/4"}, {"k", "count-in: 1 bar, 2 bars or off"}, {"g", "back to the tempo of the layers"},
	}, sound, []picturedHint{
		{"t", "its next take"}, {"x", "throw its take away, or bring it back"}, {"i", "its other input"}, {"esc", leaves},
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
