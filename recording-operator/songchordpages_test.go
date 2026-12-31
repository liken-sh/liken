package main

import (
	"strings"
	"testing"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// barsOf has the chords of a take that begins with its files, a bar of 2.4 seconds for each word.
// A plus divides the bar, and a question mark is a chord without a name.
func barsOf(take, bars string) recording.TakeChords {
	const bar = int64(2.4 * songRate)
	found := recording.TakeChords{Take: take, Inputs: []string{"guitar"}}
	for index, words := range strings.Fields(bars) {
		names := strings.Split(words, "+")
		for part, name := range names {
			length := bar / int64(len(names))
			found.Chords = append(found.Chords, recording.TakeChord{Name: strings.Trim(name, "?"), From: int64(index)*bar + int64(part)*length, Frames: length})
		}
	}
	return found
}

func again(times int, bars string) string { return strings.Repeat(bars+" ", times) }

// chordsOpened opens a song whose guitar plays these bars from the start to the end.
func chordsOpened(t *testing.T, bars string, sections []recording.Section, layers ...string) *evening {
	song := oldSong("Harbor Lights", 2.4*float64(len(strings.Fields(bars))), layers...)
	song.Spec.Sections, song.Status.Chords = sections, []recording.TakeChords{barsOf("t1", bars)}
	e := opened(t, song)
	e.f.chordTracks = map[string]bool{"guitar": true}
	versions := map[string]int64{}
	for index, layer := range song.Spec.Layers {
		versions[layer.ID] = int64(20 + index)
	}
	return e.waves(versions)
}

// threeMinutes is a long song at 1:13, which somebody listens to.
func threeMinutes(bars string, sections ...recording.Section) func(*testing.T) *evening {
	return func(t *testing.T) *evening {
		e := chordsOpened(t, bars, sections, "guitar", "guitar 2", "bass", "vocal", "vocal 2")
		e.key("enter")
		e.until(73.4)
		return e
	}
}

func sectionsAt(names ...string) (sections []recording.Section) {
	for index, name := range names {
		bars := []int64{8, 24, 36, 52, 64}[index]
		sections = append(sections, recording.Section{Letter: string(rune('A' + index)), Name: name, At: bars * int64(2.4*songRate)})
	}
	return sections
}

// chordPages has the songs whose chords the screen draws in each of its ways. Their keys are those of
// every song, so allPages leaves them out.
func chordPages() map[string]func(t *testing.T) *evening {
	verse, chorus := "Am F C G", again(2, "F G Am C+G")
	whole := again(6, verse) + chorus + "F F G G " + again(4, verse) + chorus + "Dm Dm E E " + chorus + "Am Am Am"
	sections := sectionsAt("verse", "chorus", "verse 2", "chorus 2", "end")
	oneMinute := func(bars string) func(t *testing.T) *evening {
		return func(t *testing.T) *evening {
			e := chordsOpened(t, bars, []recording.Section{{Letter: "A", Name: "chorus", At: 24 * songRate}}, "guitar")
			e.key("enter")
			e.until(21.5)
			return e
		}
	}
	return map[string]func(t *testing.T) *evening{
		"song-chords": func(t *testing.T) *evening {
			e := chordsOpened(t, "Am F C G Am F C Dm+G", nil, "guitar").saving()
			e.key("space")
			e.until(0)
			e.loud["guitar"] = -20
			e.until(8.1)
			return e
		},
		"song-chords-not-sure":    oneMinute("Am F ? G Am F C G Am ?+G C G ? F C G Am"),
		"song-chords-many":        oneMinute(again(5, "C+Am Dm+G Em+A+Dm+G C+F")),
		"song-chords-long-names":  oneMinute(again(2, "F#m7b5 B7 Em C#m7b5+F#7 Bbmaj7 Ebmaj7 A7sus4 D7") + "F#m7b5 B7 Em Em"),
		"song-chords-sections":    threeMinutes(whole, sections...),
		"song-chords-no-sections": threeMinutes(whole),
		"song-chords-one-row":     threeMinutes(again(18, verse)+"Am Am", sections...),
		"song-chords-long-rows":   threeMinutes(again(3, again(2, "F#m7b5 B7 Em C#m7b5+F#7")+again(4, "Bbmaj7 Ebmaj7 A7sus4 D7"))+"Em Em", sections...),
	}
}
